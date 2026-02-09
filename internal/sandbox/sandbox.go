package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/google/uuid"
)

type Sandbox struct {
	ID          string
	ContainerID string
	Image       string
	client      *client.Client
	timeout     time.Duration
	memoryMB    int64
	cpus        int64
}

type ExecuteRequest struct {
	Command  string            `json:"command"`
	Language string            `json:"language"`
	Code     string            `json:"code,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Timeout  int               `json:"timeout,omitempty"`
	Image    string            `json:"image,omitempty"`
}

type ExecuteResponse struct {
	SandboxID string `json:"sandbox_id"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exit_code"`
	Error     string `json:"error,omitempty"`
	Duration  int64  `json:"duration_ms"`
}

type Manager struct {
	client      *client.Client
	defaultImg  string
	timeout     time.Duration
	maxMemoryMB int64
	maxCPUs     int64
}

func NewManager(dockerHost, defaultImage string, timeoutSec int, memoryMB, cpus int64) (*Manager, error) {
	var cli *client.Client
	var err error

	if dockerHost != "" {
		cli, err = client.NewClientWithOpts(client.WithHost(dockerHost), client.WithAPIVersionNegotiation())
	} else {
		cli, err = client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	}

	if err != nil {
		return nil, fmt.Errorf("failed to create Docker client: %w", err)
	}

	return &Manager{
		client:      cli,
		defaultImg:  defaultImage,
		timeout:     time.Duration(timeoutSec) * time.Second,
		maxMemoryMB: memoryMB,
		maxCPUs:     cpus,
	}, nil
}

func (m *Manager) CreateSandbox(ctx context.Context, image string) (*Sandbox, error) {
	if image == "" {
		image = m.defaultImg
	}

	if err := m.ensureImage(ctx, image); err != nil {
		return nil, fmt.Errorf("failed to ensure image: %w", err)
	}

	containerConfig := &container.Config{
		Image:        image,
		Cmd:          []string{"sleep", "infinity"},
		Tty:          false,
		AttachStdout: true,
		AttachStderr: true,
		WorkingDir:   "/workspace",
	}

	hostConfig := &container.HostConfig{
		Resources: container.Resources{
			Memory:   m.maxMemoryMB * 1024 * 1024,
			NanoCPUs: m.maxCPUs * 1e9,
		},
		AutoRemove:  false,
		NetworkMode: "none",
	}

	resp, err := m.client.ContainerCreate(ctx, containerConfig, hostConfig, nil, nil, "")
	if err != nil {
		return nil, fmt.Errorf("failed to create container: %w", err)
	}

	if err := m.client.ContainerStart(ctx, resp.ID, types.ContainerStartOptions{}); err != nil {
		return nil, fmt.Errorf("failed to start container: %w", err)
	}

	return &Sandbox{
		ID:          uuid.New().String(),
		ContainerID: resp.ID,
		Image:       image,
		client:      m.client,
		timeout:     m.timeout,
		memoryMB:    m.maxMemoryMB,
		cpus:        m.maxCPUs,
	}, nil
}

func (m *Manager) Execute(ctx context.Context, req *ExecuteRequest) (*ExecuteResponse, error) {
	start := time.Now()

	image := req.Image
	if image == "" {
		image = m.defaultImg
	}

	timeout := m.timeout
	if req.Timeout > 0 {
		timeout = time.Duration(req.Timeout) * time.Second
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	fmt.Printf("[DEBUG] Creating sandbox with image: %s\n", image)
	sb, err := m.CreateSandbox(execCtx, image)
	if err != nil {
		return &ExecuteResponse{
			Error: fmt.Sprintf("failed to create sandbox: %v", err),
		}, err
	}
	defer sb.Destroy(context.Background())

	fmt.Printf("[DEBUG] Running command: %s\n", req.Command)
	stdout, stderr, exitCode, err := sb.Run(execCtx, req.Command, req.Env)
	fmt.Printf("[DEBUG] Command completed. ExitCode: %d, Stdout len: %d\n", exitCode, len(stdout))

	duration := time.Since(start).Milliseconds()

	resp := &ExecuteResponse{
		SandboxID: sb.ID,
		Stdout:    stdout,
		Stderr:    stderr,
		ExitCode:  exitCode,
		Duration:  duration,
	}

	if err != nil {
		resp.Error = err.Error()
	}

	return resp, nil
}

func (m *Manager) ensureImage(ctx context.Context, image string) error {
	_, _, err := m.client.ImageInspectWithRaw(ctx, image)
	if err == nil {
		return nil
	}

	reader, err := m.client.ImagePull(ctx, image, types.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("failed to pull image: %w", err)
	}
	defer reader.Close()

	if _, err := io.Copy(io.Discard, reader); err != nil {
		return fmt.Errorf("failed to download image: %w", err)
	}

	return nil
}

func (s *Sandbox) Run(ctx context.Context, command string, env map[string]string) (string, string, int, error) {
	envSlice := make([]string, 0, len(env))
	for k, v := range env {
		envSlice = append(envSlice, fmt.Sprintf("%s=%s", k, v))
	}

	execConfig := types.ExecConfig{
		Cmd:          []string{"/bin/sh", "-c", command},
		Env:          envSlice,
		AttachStdout: true,
		AttachStderr: true,
	}

	execID, err := s.client.ContainerExecCreate(ctx, s.ContainerID, execConfig)
	if err != nil {
		return "", "", -1, fmt.Errorf("failed to create exec: %w", err)
	}

	resp, err := s.client.ContainerExecAttach(ctx, execID.ID, types.ExecStartCheck{})
	if err != nil {
		return "", "", -1, fmt.Errorf("failed to attach exec: %w", err)
	}
	defer resp.Close()

	type result struct {
		stdout   string
		stderr   string
		exitCode int
		err      error
	}

	resultChan := make(chan result, 1)
	go func() {
		var stdoutBuf, stderrBuf bytes.Buffer

		if _, err := stdcopy.StdCopy(&stdoutBuf, &stderrBuf, resp.Reader); err != nil {
			resultChan <- result{err: fmt.Errorf("failed to read output: %w", err), exitCode: -1}
			return
		}

		inspectResp, err := s.client.ContainerExecInspect(ctx, execID.ID)
		if err != nil {
			resultChan <- result{err: fmt.Errorf("failed to inspect exec: %w", err), exitCode: -1}
			return
		}

		resultChan <- result{
			stdout:   stdoutBuf.String(),
			stderr:   stderrBuf.String(),
			exitCode: inspectResp.ExitCode,
			err:      nil,
		}
	}()

	select {
	case <-ctx.Done():
		return "", "", 124, fmt.Errorf("execution timeout exceeded")
	case res := <-resultChan:
		if res.err != nil {
			return "", "", res.exitCode, res.err
		}
		return res.stdout, res.stderr, res.exitCode, nil
	}
}

func (s *Sandbox) Destroy(ctx context.Context) error {
	timeout := int(s.timeout.Seconds())
	return s.client.ContainerStop(ctx, s.ContainerID, container.StopOptions{
		Timeout: &timeout,
	})
}
