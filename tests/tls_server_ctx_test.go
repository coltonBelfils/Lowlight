package tests

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"lowlight/internal/driver"
)

type testCert struct {
	cert *x509.Certificate
	der  []byte
	key  *ecdsa.PrivateKey
}

func makeTestCert(t *testing.T, serial int64, tmpl *x509.Certificate, parent *testCert) *testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(serial)
	tmpl.NotBefore = time.Now().Add(-time.Hour)
	tmpl.NotAfter = time.Now().Add(time.Hour)
	signerCert, signerKey := tmpl, key
	if parent != nil {
		signerCert, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signerCert, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCert{cert: cert, der: der, key: key}
}

// writeTestServerChain writes a leaf+intermediate chain PEM and the leaf key to a temp
// dir and returns their paths plus a client config that trusts only the root.
func writeTestServerChain(t *testing.T) (certPath, keyPath string, clientCfg *tls.Config) {
	t.Helper()
	caTmpl := func(cn string) *x509.Certificate {
		return &x509.Certificate{
			Subject:               pkix.Name{CommonName: cn},
			KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
	}
	root := makeTestCert(t, 1, caTmpl("lowlight test root"), nil)
	inter := makeTestCert(t, 2, caTmpl("lowlight test intermediate"), root)
	leaf := makeTestCert(t, 3, &x509.Certificate{
		Subject:     pkix.Name{CommonName: "localhost"},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:    []string{"localhost"},
	}, inter)

	dir := t.TempDir()
	certPath = filepath.Join(dir, "chain.pem")
	keyPath = filepath.Join(dir, "key.pem")
	var chain bytes.Buffer
	for _, der := range [][]byte{leaf.der, inter.der} {
		_ = pem.Encode(&chain, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	if err := os.WriteFile(certPath, chain.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(leaf.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(root.cert)
	clientCfg = &tls.Config{RootCAs: roots, ServerName: "localhost"}

	return certPath, keyPath, clientCfg
}

// tlsSocketPair returns the client end as a net.Conn and the server end as a file to
// hand to the child process as fd 3.
func tlsSocketPair(t *testing.T) (net.Conn, *os.File) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("Socketpair failed: %v", err)
	}
	clientSide := os.NewFile(uintptr(fds[0]), "tls-client")
	serverSide := os.NewFile(uintptr(fds[1]), "tls-server")
	cliConn, err := net.FileConn(clientSide)
	_ = clientSide.Close()
	if err != nil {
		_ = serverSide.Close()
		t.Fatalf("FileConn failed: %v", err)
	}
	return cliConn, serverSide
}

// TestTLSServerCtxChain checks that ll_tls_server_ctx_new loads the whole
// certificate chain file (SSL_CTX_use_certificate_chain_file), not just the
// leaf: a client that trusts only the root must be able to verify the server.
func TestTLSServerCtxChain(t *testing.T) {
	t.Parallel()
	certPath, keyPath, clientCfg := writeTestServerChain(t)

	src := fmt.Sprintf(`
import "std/raw"

bind main = fn(): {
	let avail = unsafe sys_tls_available()
	assert(avail == 1, "libssl should be available on test host")
	let ctx = unsafe sys_tls_server_ctx_new(raw.c_str(%q), raw.c_str(%q))
	let ctx_null = unsafe ctx.is_null()
	assert(ctx_null == false, "server ctx should load the chain and key")
	let sess = unsafe sys_tls_server_handshake(ctx, 3)
	let sess_null = unsafe sess.is_null()
	assert(sess_null == false, "server handshake should succeed")
	unsafe sys_tls_close(sess)
	unsafe sys_tls_server_ctx_free(ctx)
	println("served")
}
`, certPath, keyPath)

	projRoot := projectRoot(t)
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		tmp := t.TempDir()
		outBin := filepath.Join(tmp, "tls_server_ctx_"+string(backend))
		if _, err := driver.Build(driver.Options{
			EntryPath:   filepath.Join(tmp, "main.ll"),
			SrcOverride: src,
			ProjectRoot: projRoot,
			Backend:     backend,
			OutPath:     outBin,
			ExtraCFlags: strictCFlags,
		}); err != nil {
			t.Fatalf("[%s] Build failed: %v", backend, err)
		}

		cliConn, serverSide := tlsSocketPair(t)
		cliDone := make(chan error, 1)
		go func() {
			tc := tls.Client(cliConn, clientCfg)
			_ = tc.SetDeadline(time.Now().Add(20 * time.Second))
			err := tc.Handshake()
			if err == nil {
				// Drain until the server's close_notify so the server is not
				// writing (session tickets, close_notify) into a closed socket.
				_, _ = io.Copy(io.Discard, tc)
			}
			_ = tc.Close()
			cliDone <- err
		}()

		var stdout, stderr bytes.Buffer
		cmd := exec.Command(outBin)
		cmd.ExtraFiles = []*os.File{serverSide}
		cmd.Env = append(os.Environ(), "LOWLIGHT_CHECK_LEAKS=1", "ASAN_OPTIONS=detect_leaks=0")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		_ = serverSide.Close()
		cliErr := <-cliDone

		if cliErr != nil {
			t.Fatalf("[%s] client handshake failed (chain not served?): %v\nstdout=%q\nstderr=%q", backend, cliErr, stdout.String(), stderr.String())
		}
		if runErr != nil {
			t.Fatalf("[%s] execution failed: %v\nstdout=%q\nstderr=%q", backend, runErr, stdout.String(), stderr.String())
		}
		if stdout.String() != "served\n" {
			t.Fatalf("[%s] expected \"served\\n\", got %q (stderr=%q)", backend, stdout.String(), stderr.String())
		}
	}
}

// TestTLSRecvTimeoutAndEOF checks ll_tls_recv / ll_tls_send_all semantics on both
// backends: an idle read with a timeout returns -2, data then arrives, a reply is
// sent, and the peer's close_notify reads as 0.
func TestTLSRecvTimeoutAndEOF(t *testing.T) {
	t.Parallel()
	certPath, keyPath, clientCfg := writeTestServerChain(t)

	src := fmt.Sprintf(`
import "std/raw"

bind main = fn(): {
	let ctx = unsafe sys_tls_server_ctx_new(raw.c_str(%q), raw.c_str(%q))
	let ctx_null = unsafe ctx.is_null()
	assert(ctx_null == false, "server ctx")
	let sess = unsafe sys_tls_server_handshake(ctx, 3)
	let sess_null = unsafe sess.is_null()
	assert(sess_null == false, "handshake")
	let r1 = unsafe {
		let buf = raw.alloc[u8](64)
		let n = sys_tls_recv(sess, buf, 64, 200)
		raw.free(buf)
		n
	}
	println("idle=$r1")
	let r2 = unsafe {
		let buf = raw.alloc[u8](64)
		let n = sys_tls_recv(sess, buf, 64, 10000)
		raw.free(buf)
		n
	}
	println("data=$r2")
	let reply = "pong"
	let s = unsafe sys_tls_send_all(sess, raw.c_str(reply), reply.len())
	println("send=$s")
	let r3 = unsafe {
		let buf = raw.alloc[u8](64)
		let n = sys_tls_recv(sess, buf, 64, 10000)
		raw.free(buf)
		n
	}
	println("eof=$r3")
	unsafe sys_tls_close(sess)
	unsafe sys_tls_server_ctx_free(ctx)
}
`, certPath, keyPath)

	projRoot := projectRoot(t)
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		tmp := t.TempDir()
		outBin := filepath.Join(tmp, "tls_recv_"+string(backend))
		if _, err := driver.Build(driver.Options{
			EntryPath:   filepath.Join(tmp, "main.ll"),
			SrcOverride: src,
			ProjectRoot: projRoot,
			Backend:     backend,
			OutPath:     outBin,
			ExtraCFlags: strictCFlags,
		}); err != nil {
			t.Fatalf("[%s] Build failed: %v", backend, err)
		}

		cliConn, serverSide := tlsSocketPair(t)
		cliDone := make(chan error, 1)
		go func() {
			tc := tls.Client(cliConn, clientCfg)
			defer tc.Close()
			_ = tc.SetDeadline(time.Now().Add(20 * time.Second))
			if err := tc.Handshake(); err != nil {
				cliDone <- fmt.Errorf("handshake: %w", err)
				return
			}
			time.Sleep(700 * time.Millisecond) // let the server's 200ms read time out
			if _, err := tc.Write([]byte("ping")); err != nil {
				cliDone <- fmt.Errorf("write: %w", err)
				return
			}
			got := make([]byte, 4)
			if _, err := io.ReadFull(tc, got); err != nil || string(got) != "pong" {
				cliDone <- fmt.Errorf("read reply: %q, %v", got, err)
				return
			}
			_ = tc.CloseWrite() // close_notify
			_, _ = io.Copy(io.Discard, tc)
			cliDone <- nil
		}()

		var stdout, stderr bytes.Buffer
		cmd := exec.Command(outBin)
		cmd.ExtraFiles = []*os.File{serverSide}
		cmd.Env = append(os.Environ(), "LOWLIGHT_CHECK_LEAKS=1", "ASAN_OPTIONS=detect_leaks=0")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		_ = serverSide.Close()
		cliErr := <-cliDone

		if runErr != nil {
			t.Fatalf("[%s] execution failed: %v\nstdout=%q\nstderr=%q", backend, runErr, stdout.String(), stderr.String())
		}
		if cliErr != nil {
			t.Fatalf("[%s] client: %v\nstdout=%q", backend, cliErr, stdout.String())
		}
		want := "idle=-2\ndata=4\nsend=0\neof=0\n"
		if stdout.String() != want {
			t.Fatalf("[%s] expected %q, got %q (stderr=%q)", backend, want, stdout.String(), stderr.String())
		}
	}
}
