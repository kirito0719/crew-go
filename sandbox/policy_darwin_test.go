//go:build integration && darwin

package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crew-go/sandbox"
)

// 模拟部署后端只派发固定探针，并把真实子进程的结果交给框架工具。
type localPolicyProbe struct {
	python, dir, endpoint string
}

func (p localPolicyProbe) Exec(ctx context.Context, request string) (*sandbox.ExecResult, error) {
	const script = `
import errno, os, resource, signal, socket, sys, time
action, root, port = sys.argv[1:]
def denied(call, codes):
    try:
        call()
    except OSError as exc:
        if exc.errno in codes:
            return
        raise
    raise AssertionError("operation unexpectedly allowed")
if action == "wait":
    open(root + "/out/started", "x").close()
    time.sleep(30)
elif action == "policy":
    assert open(root + "/input").read() == "fixture"
    denied(lambda: open(root + "/input", "w"), {errno.EACCES, errno.EPERM})
    denied(lambda: socket.create_connection(("127.0.0.1", int(port)), 1), {errno.EACCES, errno.EPERM})
    resource.setrlimit(resource.RLIMIT_FSIZE, (1024, 1024))
    signal.signal(signal.SIGXFSZ, signal.SIG_IGN)
    with open(root + "/out/data", "wb", buffering=0) as f:
        assert f.write(b"x" * 1024) == 1024
        denied(lambda: f.write(b"x"), {errno.EFBIG})
    print("policy-ok")
else:
    raise ValueError(action)
`
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-D", "OUTPUT="+filepath.Join(p.dir, "out"), "-p",
		`(version 1)(allow default)(deny network*)(deny file-write*)(allow file-write* (subpath (param "OUTPUT")))`,
		p.python, "-I", "-S", "-c", script, request, p.dir, p.endpoint)
	data, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("policy probe: %w: %s", err, data)
	}
	return &sandbox.ExecResult{Output: string(data), ExitCode: new(0)}, nil
}

func TestSimulationLocalSandboxPolicy(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "out"), 0700); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "input")
	if err := os.WriteFile(input, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tl := sandbox.NewBashTool(localPolicyProbe{python, dir, port})
	r, err := tl.Call(t.Context(), map[string]any{"command": "policy"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fmt.Sprint(r.Output), "policy-ok") {
		t.Fatalf("tool output: %v", r.Output)
	}
	data, err := os.ReadFile(input)
	if err != nil || string(data) != "fixture" {
		t.Fatalf("input changed: %q %v", data, err)
	}
	info, err := os.Stat(filepath.Join(dir, "out", "data"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 1024 {
		t.Fatalf("output size %d", info.Size())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan struct{})
	var runErr error
	go func() { defer close(done); _, runErr = tl.Call(ctx, map[string]any{"command": "wait"}) }()
	defer func() { cancel(); <-done }()
	for {
		if _, err := os.Stat(filepath.Join(dir, "out", "started")); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case <-done:
			t.Fatalf("child exited before readiness: %v", runErr)
		case <-ctx.Done():
			t.Fatal("child did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	<-done
	if !errors.Is(runErr, context.Canceled) {
		t.Fatalf("cancelled child: %v", runErr)
	}
}
