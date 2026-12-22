package tests

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"lowlight/internal/driver"
)

func generateSelfSignedTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{der},
			PrivateKey:  key,
		}},
	}
}

func TestTLSVerify(t *testing.T) {
	t.Parallel()
	tlsCfg := generateSelfSignedTLSConfig(t)
	src := `
import "std/raw"

bind main = fn(): {
	let avail = unsafe sys_tls_available()
	assert(avail == 1, "libssl should be available on test host")
	let sess = unsafe sys_tls_client_handshake(3, raw.c_str("localhost"))
	assert(unsafe sess.is_null(), "untrusted self-signed certificate must be rejected by SSL_VERIFY_PEER")
	println("rejected")
}
`
	root := projectRoot(t)
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		tmp := t.TempDir()
		outBin := filepath.Join(tmp, "tls_verify_"+string(backend))
		if _, err := driver.Build(driver.Options{
			EntryPath:   filepath.Join(tmp, "main.ll"),
			SrcOverride: src,
			ProjectRoot: root,
			Backend:     backend,
			OutPath:     outBin,
			ExtraCFlags: strictCFlags,
		}); err != nil {
			t.Fatalf("[%s] Build failed: %v", backend, err)
		}

		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			t.Fatalf("Socketpair failed: %v", err)
		}
		serverFile := os.NewFile(uintptr(fds[0]), "tls-server")
		clientFile := os.NewFile(uintptr(fds[1]), "tls-client")

		srvConn, err := net.FileConn(serverFile)
		_ = serverFile.Close()
		if err != nil {
			_ = clientFile.Close()
			t.Fatalf("FileConn failed: %v", err)
		}

		srvDone := make(chan error, 1)
		go func() {
			ts := tls.Server(srvConn, tlsCfg)
			err := ts.Handshake()
			_ = ts.Close()
			srvDone <- err
		}()

		var stdout, stderr bytes.Buffer
		cmd := exec.Command(outBin)
		cmd.ExtraFiles = []*os.File{clientFile}
		cmd.Env = append(os.Environ(), "LOWLIGHT_CHECK_LEAKS=1", "ASAN_OPTIONS=detect_leaks=0")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		_ = clientFile.Close()
		<-srvDone

		if runErr != nil {
			t.Fatalf("[%s] execution failed: %v\nstdout=%q\nstderr=%q", backend, runErr, stdout.String(), stderr.String())
		}
		if stdout.String() != "rejected\n" {
			t.Fatalf("[%s] expected \"rejected\\n\", got %q (stderr=%q)", backend, stdout.String(), stderr.String())
		}
	}
}

func TestStackOverflowPanic(t *testing.T) {
	t.Parallel()
	src := `
bind burn_stack = fn(n: int) int: {
	let frame: [128: u8] = [128: u8(n & 255)]
	if(n < 0): 0
	else: int(frame[0]) + burn_stack(n + 1)
}

bind main = fn() int: {
	burn_stack(0)
}
`
	root := projectRoot(t)
	for _, backend := range []driver.BackendKind{driver.BackendLLVM, driver.BackendC11} {
		tmp := t.TempDir()
		outBin := filepath.Join(tmp, "stack_overflow_"+string(backend))
		if _, err := driver.Build(driver.Options{
			EntryPath:   filepath.Join(tmp, "main.ll"),
			SrcOverride: src,
			ProjectRoot: root,
			Backend:     backend,
			OutPath:     outBin,
		}); err != nil {
			t.Fatalf("[%s] Build failed: %v", backend, err)
		}

		var stdout, stderr bytes.Buffer
		cmd := exec.Command(outBin)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if err == nil {
			t.Fatalf("[%s] expected non-zero exit on stack overflow, got exit 0 (stdout=%q stderr=%q)", backend, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "lowlight panic: stack overflow") {
			t.Fatalf("[%s] expected Lowlight stack-overflow panic message on stderr, got err=%v stderr=%q", backend, err, stderr.String())
		}
	}
}
