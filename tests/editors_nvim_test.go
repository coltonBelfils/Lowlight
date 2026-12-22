package tests

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runNvim runs a Lua script in a headless nvim with the Lowlight plugin loaded and lowlight on
// PATH, and returns what the script wrote to the file named by the global `out`.
func runNvim(t *testing.T, dir, script string, rtp ...string) string {
	t.Helper()
	got, _ := runNvimWithLog(t, dir, script, rtp...)
	return got
}

func runNvimWithLog(t *testing.T, dir, script string, rtp ...string) (string, string) {
	t.Helper()
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim not found")
	}
	cli := lowlightCLI(t)
	out := filepath.Join(dir, "out.txt")
	var prelude strings.Builder
	for _, p := range rtp {
		prelude.WriteString("vim.opt.rtp:prepend(" + luaString(p) + ")\n")
	}
	prelude.WriteString("vim.cmd('filetype on')\nout = " + luaString(out) + "\n")
	prelude.WriteString("dofile(" + luaString(filepath.Join(projectRoot(t), "editors", "nvim", "init.lua")) + ")\n")
	file := filepath.Join(dir, "test.lua")
	if err := os.WriteFile(file, []byte(prelude.String()+script), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, nvim, "--headless", "-u", "NONE", "-i", "NONE", "-c", "luafile "+file)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PATH="+filepath.Dir(cli)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"LOWLIGHT_ROOT="+projectRoot(t), "LOWLIGHT_CACHE="+t.TempDir(), "XDG_STATE_HOME="+t.TempDir())
	log, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("nvim hung\n%s", log)
	}
	if err != nil {
		t.Fatalf("nvim: %v\n%s", err, log)
	}
	result, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the script wrote no result\n%s", log)
	}
	return string(result), string(log)
}

func luaString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func TestNvimPluginWithoutDAP(t *testing.T) {
	t.Parallel()
	dir := dapDir(t)
	got, log := runNvimWithLog(t, dir, `
vim.cmd('edit app.ll')
local cl_ok = true
if vim.lsp.codelens and vim.lsp.codelens.is_enabled then
  cl_ok = vim.lsp.codelens.is_enabled({ bufnr = 0 })
end
local f = io.open(out, 'w')
f:write(vim.bo.filetype .. ' ' .. tostring(_G.LowlightDebug.setup()) .. ' ' .. tostring(cl_ok) .. ' ' .. vim.v.errmsg)
f:close()
vim.cmd('qa!')
`)
	if got != "lowlight nil true " {
		t.Errorf("got %q", got)
	}
	if strings.Contains(strings.ToLower(log), "deprecated") {
		t.Errorf("unexpected deprecation warning in nvim output:\n%s", log)
	}
}

// TestNvimDAP needs nvim-dap: set LOWLIGHT_NVIM_DAP to a checkout of
// https://github.com/mfussenegger/nvim-dap.
func TestNvimDAP(t *testing.T) {
	t.Parallel()
	dapPlugin := os.Getenv("LOWLIGHT_NVIM_DAP")
	if dapPlugin == "" {
		t.Skip("LOWLIGHT_NVIM_DAP is not set")
	}
	lldbPath(t)
	dir := dapDir(t)
	got := runNvim(t, dir, `
vim.cmd('edit app.ll')
local dap = require('dap')
vim.api.nvim_win_set_cursor(0, { 9, 0 })
dap.set_breakpoint()
local stopped
dap.listeners.after.event_stopped['lowlight-test'] = function(_, body) stopped = body end
dap.run(_G.LowlightDebug.config(vim.fn.expand('%:p')))
local ok = vim.wait(90000, function()
  local s = dap.session()
  return stopped ~= nil and s ~= nil and s.current_frame ~= nil
end, 100)
local f = io.open(out, 'w')
if ok then
  f:write(stopped.reason .. ' ' .. dap.session().current_frame.name .. ':' .. dap.session().current_frame.line)
else
  f:write('timed out')
end
f:close()
dap.terminate()
vim.wait(10000, function() return dap.session() == nil end, 100)
vim.cmd('qa!')
`, dapPlugin)
	if got != "breakpoint main:9" {
		t.Errorf("got %q", got)
	}
}
