package sandbox

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestExecuteBasic(t *testing.T) {
	mgr, err := NewManager("", "ubuntu:22.04", 30, 512, 1, true, 30)
	if err != nil {
		t.Fatalf("NewManager error: %v", err)
	}
	defer mgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := mgr.Execute(ctx, &ExecuteRequest{
		Command:  "echo 'Hello Sandbox'",
		Language: "bash",
		Image:    "ubuntu:22.04",
	})
	if err != nil {
		t.Fatalf("Execute error: %v, resp: %+v", err, resp)
	}

	t.Logf("Result: stdout=%q, stderr=%q, exit_code=%d", resp.Stdout, resp.Stderr, resp.ExitCode)
	if resp.ExitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", resp.ExitCode)
	}
	if resp.Stdout != "Hello Sandbox\n" {
		t.Fatalf("expected 'Hello Sandbox\n', got %q", resp.Stdout)
	}
}

func TestPersistentSandboxLifecycle(t *testing.T) {
	mgr, err := NewManager("", "ubuntu:22.04", 60, 512, 1, true, 30)
	if err != nil {
		t.Fatalf("NewManager error: %v", err)
	}
	defer mgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Create sandbox
	sb, err := mgr.CreateSandbox(ctx, "ubuntu:22.04", 60)
	if err != nil {
		t.Fatalf("CreateSandbox error: %v", err)
	}
	defer func() {
		_ = mgr.DestroySandbox(context.Background(), sb.ID)
	}()

	// 2. Get sandbox
	fetched, err := mgr.GetSandbox(sb.ID)
	if err != nil {
		t.Fatalf("GetSandbox error: %v", err)
	}
	if fetched.ID != sb.ID {
		t.Fatalf("expected sandbox ID %s, got %s", sb.ID, fetched.ID)
	}

	// 3. List sandboxes
	list := mgr.ListSandboxes()
	found := false
	for _, item := range list {
		if item.ID == sb.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected sandbox %s in list, but not found", sb.ID)
	}

	// 4. Run command in persistent sandbox
	resp, err := mgr.Execute(ctx, &ExecuteRequest{
		SandboxID: sb.ID,
		Command:   "VAR=123 && echo \"Value is $VAR\"",
	})
	if err != nil {
		t.Fatalf("Execute in persistent sandbox error: %v", err)
	}
	if resp.Stdout != "Value is 123\n" {
		t.Fatalf("expected 'Value is 123\n', got %q", resp.Stdout)
	}

	// 5. Test streaming execution
	var stdoutBuf, stderrBuf bytes.Buffer
	exitCode, err := sb.RunStream(ctx, "echo 'streamed stdout' && echo 'streamed stderr' >&2", nil, &stdoutBuf, &stderrBuf)
	if err != nil {
		t.Fatalf("RunStream error: %v", err)
	}
	if exitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", exitCode)
	}
	if stdoutBuf.String() != "streamed stdout\n" {
		t.Fatalf("expected 'streamed stdout\n', got %q", stdoutBuf.String())
	}
	if stderrBuf.String() != "streamed stderr\n" {
		t.Fatalf("expected 'streamed stderr\n', got %q", stderrBuf.String())
	}

	// 6. Renew sandbox
	renewed, err := mgr.RenewSandbox(sb.ID, 120*time.Second)
	if err != nil {
		t.Fatalf("RenewSandbox error: %v", err)
	}
	if renewed.timeout != 120*time.Second {
		t.Fatalf("expected timeout 120s, got %v", renewed.timeout)
	}

	// 7. Destroy sandbox
	if err := mgr.DestroySandbox(ctx, sb.ID); err != nil {
		t.Fatalf("DestroySandbox error: %v", err)
	}

	// Verify it's gone
	_, err = mgr.GetSandbox(sb.ID)
	if err == nil {
		t.Fatalf("expected GetSandbox to fail after destroy, but succeeded")
	}
}
