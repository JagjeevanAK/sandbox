package filesystem

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/client"
)

type FileInfo struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"is_dir"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode,omitempty"`
	ModTime time.Time `json:"mod_time,omitempty"`
}

type FileOperation struct {
	client      *client.Client
	containerID string
}

func NewFileOperation(cli *client.Client, containerID string) *FileOperation {
	return &FileOperation{
		client:      cli,
		containerID: containerID,
	}
}

func (f *FileOperation) WriteFile(ctx context.Context, path string, content []byte) error {
	cleanPath := filepath.Clean(path)
	dir, filename := filepath.Split(cleanPath)
	if dir == "" {
		dir = "/"
	}

	// Ensure parent directory exists inside the container
	if err := f.MakeDir(ctx, dir); err != nil {
		return fmt.Errorf("failed to create parent directory %s: %w", dir, err)
	}

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	header := &tar.Header{
		Name:    filename,
		Mode:    0644,
		Size:    int64(len(content)),
		ModTime: time.Now(),
	}

	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("failed to write tar header: %w", err)
	}

	if _, err := tw.Write(content); err != nil {
		return fmt.Errorf("failed to write tar content: %w", err)
	}

	if err := tw.Close(); err != nil {
		return fmt.Errorf("failed to close tar writer: %w", err)
	}

	return f.client.CopyToContainer(ctx, f.containerID, dir, &buf, types.CopyToContainerOptions{})
}

func (f *FileOperation) ReadFile(ctx context.Context, path string) ([]byte, error) {
	reader, stat, err := f.client.CopyFromContainer(ctx, f.containerID, path)
	if err != nil {
		return nil, fmt.Errorf("failed to copy from container: %w", err)
	}
	defer reader.Close()

	if stat.Mode.IsDir() {
		return nil, fmt.Errorf("path '%s' is a directory", path)
	}

	tr := tar.NewReader(reader)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read tar: %w", err)
		}

		if header.Typeflag == tar.TypeDir {
			continue
		}

		return io.ReadAll(tr)
	}

	return nil, fmt.Errorf("file not found in archive: %s", path)
}

func (f *FileOperation) ListFiles(ctx context.Context, path string) ([]FileInfo, error) {
	if strings.TrimSpace(path) == "" {
		path = "/workspace"
	}

	reader, stat, err := f.client.CopyFromContainer(ctx, f.containerID, path)
	if err != nil {
		return nil, fmt.Errorf("failed to copy from container: %w", err)
	}
	defer reader.Close()

	var files []FileInfo
	tr := tar.NewReader(reader)

	baseName := stat.Name
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read tar: %w", err)
		}

		// Skip the root requested folder entry itself
		name := strings.TrimPrefix(header.Name, baseName)
		name = strings.TrimPrefix(name, "/")
		if name == "" {
			continue
		}

		isDir := header.Typeflag == tar.TypeDir
		itemPath := filepath.Join(path, name)

		files = append(files, FileInfo{
			Name:    filepath.Base(name),
			Path:    itemPath,
			IsDir:   isDir,
			Size:    header.Size,
			Mode:    header.FileInfo().Mode().String(),
			ModTime: header.ModTime,
		})
	}

	return files, nil
}

func (f *FileOperation) MakeDir(ctx context.Context, path string) error {
	cleanPath := filepath.Clean(path)
	if cleanPath == "." || cleanPath == "/" {
		return nil
	}
	return f.execCommand(ctx, []string{"/bin/sh", "-c", fmt.Sprintf("mkdir -p %s", cleanPath)})
}

func (f *FileOperation) Remove(ctx context.Context, path string) error {
	cleanPath := filepath.Clean(path)
	if cleanPath == "/" || cleanPath == "." {
		return fmt.Errorf("cannot remove root directory '%s'", path)
	}
	return f.execCommand(ctx, []string{"/bin/sh", "-c", fmt.Sprintf("rm -rf %s", cleanPath)})
}

func (f *FileOperation) Stat(ctx context.Context, path string) (*FileInfo, error) {
	stat, err := f.client.ContainerStatPath(ctx, f.containerID, path)
	if err != nil {
		return nil, fmt.Errorf("failed to stat path: %w", err)
	}

	isDir := stat.Mode.IsDir()
	return &FileInfo{
		Name:    stat.Name,
		Path:    filepath.Clean(path),
		IsDir:   isDir,
		Size:    stat.Size,
		Mode:    stat.Mode.String(),
		ModTime: stat.Mtime,
	}, nil
}

func (f *FileOperation) execCommand(ctx context.Context, cmd []string) error {
	execCfg := types.ExecConfig{
		Cmd:          cmd,
		AttachStdout: false,
		AttachStderr: true,
	}

	execID, err := f.client.ContainerExecCreate(ctx, f.containerID, execCfg)
	if err != nil {
		return fmt.Errorf("failed to create exec: %w", err)
	}

	resp, err := f.client.ContainerExecAttach(ctx, execID.ID, types.ExecStartCheck{})
	if err != nil {
		return fmt.Errorf("failed to attach exec: %w", err)
	}
	defer resp.Close()

	var errBuf bytes.Buffer
	_, _ = io.Copy(&errBuf, resp.Reader)

	inspect, err := f.client.ContainerExecInspect(ctx, execID.ID)
	if err != nil {
		return fmt.Errorf("failed to inspect exec: %w", err)
	}

	if inspect.ExitCode != 0 {
		return fmt.Errorf("command exited with code %d: %s", inspect.ExitCode, errBuf.String())
	}

	return nil
}
