package filesystem

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/client"
)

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
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	dir, filename := filepath.Split(path)
	if dir == "" {
		dir = "/"
	}

	header := &tar.Header{
		Name: filename,
		Mode: 0644,
		Size: int64(len(content)),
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
	reader, _, err := f.client.CopyFromContainer(ctx, f.containerID, path)
	if err != nil {
		return nil, fmt.Errorf("failed to copy from container: %w", err)
	}
	defer reader.Close()

	tr := tar.NewReader(reader)
	if _, err := tr.Next(); err != nil {
		return nil, fmt.Errorf("failed to read tar header: %w", err)
	}

	content, err := io.ReadAll(tr)
	if err != nil {
		return nil, fmt.Errorf("failed to read tar content: %w", err)
	}

	return content, nil
}

func (f *FileOperation) ListFiles(ctx context.Context, path string) ([]string, error) {
	reader, _, err := f.client.CopyFromContainer(ctx, f.containerID, path)
	if err != nil {
		return nil, fmt.Errorf("failed to copy from container: %w", err)
	}
	defer reader.Close()

	var files []string
	tr := tar.NewReader(reader)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read tar: %w", err)
		}

		files = append(files, header.Name)
	}

	return files, nil
}
