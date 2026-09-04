package filesystem

import (
	"context"
	"testing"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

func TestFilesystemOperations(t *testing.T) {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatalf("failed to create docker client: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Start a temporary test container
	resp, err := cli.ContainerCreate(ctx, &container.Config{
		Image:      "ubuntu:22.04",
		Cmd:        []string{"tail", "-f", "/dev/null"},
		WorkingDir: "/workspace",
	}, nil, nil, nil, "")
	if err != nil {
		t.Fatalf("failed to create container: %v", err)
	}
	defer func() {
		stopTimeout := 2
		_ = cli.ContainerStop(context.Background(), resp.ID, container.StopOptions{Timeout: &stopTimeout})
		_ = cli.ContainerRemove(context.Background(), resp.ID, types.ContainerRemoveOptions{Force: true})
	}()

	if err := cli.ContainerStart(ctx, resp.ID, types.ContainerStartOptions{}); err != nil {
		t.Fatalf("failed to start container: %v", err)
	}

	fs := NewFileOperation(cli, resp.ID)

	// 1. Test MakeDir
	subDir := "/workspace/testdir/nested"
	if err := fs.MakeDir(ctx, subDir); err != nil {
		t.Fatalf("MakeDir failed: %v", err)
	}

	// 2. Test WriteFile in nested directory
	filePath := "/workspace/testdir/nested/hello.txt"
	testContent := []byte("Hello, E2B Filesystem!")
	if err := fs.WriteFile(ctx, filePath, testContent); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	// 3. Test ReadFile
	readBack, err := fs.ReadFile(ctx, filePath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(readBack) != string(testContent) {
		t.Fatalf("ReadFile mismatch: expected %q, got %q", string(testContent), string(readBack))
	}

	// 4. Test Stat
	stat, err := fs.Stat(ctx, filePath)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if stat.IsDir {
		t.Fatalf("expected file, got isDir=true")
	}
	if stat.Size != int64(len(testContent)) {
		t.Fatalf("expected size %d, got %d", len(testContent), stat.Size)
	}

	// 5. Test ListFiles
	files, err := fs.ListFiles(ctx, "/workspace/testdir")
	if err != nil {
		t.Fatalf("ListFiles failed: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("expected files in testdir, got 0")
	}

	// 6. Test Remove
	if err := fs.Remove(ctx, "/workspace/testdir"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}

	// Verify it was removed
	_, err = fs.ReadFile(ctx, filePath)
	if err == nil {
		t.Fatalf("expected ReadFile to fail after removal, but succeeded")
	}
}
