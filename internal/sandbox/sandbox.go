package sandbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/google/uuid"
	"github.com/sandbox-go/internal/filesystem"
)

type Sandbox struct {
	ID           string    `json:"sandbox_id"`
	ContainerID  string    `json:"container_id"`
	Image        string    `json:"image"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
	ExpiresAt    time.Time `json:"expires_at"`

	client   *client.Client
	fs       *filesystem.FileOperation
	timeout  time.Duration
	memoryMB int64
	cpus     int64
	mu       sync.RWMutex
}

type SandboxInfo struct {
	ID           string    `json:"sandbox_id"`
	ContainerID  string    `json:"container_id"`
	Image        string    `json:"image"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	TimeoutSec   int       `json:"timeout_seconds"`
}

type ExecuteRequest struct {
	SandboxID string            `json:"sandbox_id,omitempty"`
	Command   string            `json:"command"`
	Language  string            `json:"language,omitempty"`
	Code      string            `json:"code,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Timeout   int               `json:"timeout,omitempty"`
	Image     string            `json:"image,omitempty"`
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
	client        *client.Client
	defaultImg    string
	timeout       time.Duration
	maxMemoryMB   int64
	maxCPUs       int64
	enableNetwork bool
	sandboxes     map[string]*Sandbox
	mu            sync.RWMutex
	stopJanitor   chan struct{}
}

const fallbackImage = "ubuntu:22.04"

func NewManager(dockerHost, defaultImage string, timeoutSec int, memoryMB, cpus int64, enableNetwork bool, cleanupIntervalSec int) (*Manager, error) {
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

	if cleanupIntervalSec <= 0 {
		cleanupIntervalSec = 30
	}

	m := &Manager{
		client:        cli,
		defaultImg:    defaultImage,
		timeout:       time.Duration(timeoutSec) * time.Second,
		maxMemoryMB:   memoryMB,
		maxCPUs:       cpus,
		enableNetwork: enableNetwork,
		sandboxes:     make(map[string]*Sandbox),
		stopJanitor:   make(chan struct{}),
	}

	m.startJanitor(time.Duration(cleanupIntervalSec) * time.Second)
	return m, nil
}

func (m *Manager) Close() error {
	select {
	case <-m.stopJanitor:
	default:
		close(m.stopJanitor)
	}
	return nil
}

func (m *Manager) CreateSandbox(ctx context.Context, image string, timeoutSec int) (*Sandbox, error) {
	image = m.resolveImage(image, "")

	if err := m.ensureImage(ctx, image); err != nil {
		return nil, fmt.Errorf("failed to ensure image: %w", err)
	}

	containerConfig := &container.Config{
		Image:        image,
		Cmd:          []string{"tail", "-f", "/dev/null"},
		Tty:          false,
		AttachStdout: true,
		AttachStderr: true,
		WorkingDir:   "/workspace",
	}

	networkMode := "bridge"
	if !m.enableNetwork {
		networkMode = "none"
	}

	hostConfig := &container.HostConfig{
		Resources: container.Resources{
			Memory:   m.maxMemoryMB * 1024 * 1024,
			NanoCPUs: m.maxCPUs * 1e9,
		},
		AutoRemove:  false,
		NetworkMode: container.NetworkMode(networkMode),
	}

	resp, err := m.client.ContainerCreate(ctx, containerConfig, hostConfig, nil, nil, "")
	if err != nil {
		return nil, fmt.Errorf("failed to create container: %w", err)
	}

	if err := m.client.ContainerStart(ctx, resp.ID, types.ContainerStartOptions{}); err != nil {
		_ = m.client.ContainerRemove(ctx, resp.ID, types.ContainerRemoveOptions{Force: true})
		return nil, fmt.Errorf("failed to start container: %w", err)
	}

	sbTimeout := m.timeout
	if timeoutSec > 0 {
		sbTimeout = time.Duration(timeoutSec) * time.Second
	}

	now := time.Now()
	sb := &Sandbox{
		ID:           uuid.New().String(),
		ContainerID:  resp.ID,
		Image:        image,
		Status:       "running",
		CreatedAt:    now,
		LastActiveAt: now,
		ExpiresAt:    now.Add(sbTimeout),
		client:       m.client,
		fs:           filesystem.NewFileOperation(m.client, resp.ID),
		timeout:      sbTimeout,
		memoryMB:     m.maxMemoryMB,
		cpus:         m.maxCPUs,
	}

	m.mu.Lock()
	m.sandboxes[sb.ID] = sb
	m.mu.Unlock()

	return sb, nil
}

func (m *Manager) GetSandbox(id string) (*Sandbox, error) {
	m.mu.RLock()
	sb, exists := m.sandboxes[id]
	m.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("sandbox not found: %s", id)
	}

	return sb, nil
}

func (m *Manager) ListSandboxes() []*SandboxInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	list := make([]*SandboxInfo, 0, len(m.sandboxes))
	for _, sb := range m.sandboxes {
		list = append(list, sb.ToInfo())
	}
	return list
}

func (m *Manager) DestroySandbox(ctx context.Context, id string) error {
	m.mu.Lock()
	sb, exists := m.sandboxes[id]
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("sandbox not found: %s", id)
	}
	delete(m.sandboxes, id)
	m.mu.Unlock()

	return sb.Destroy(ctx)
}

func (m *Manager) RenewSandbox(id string, duration time.Duration) (*Sandbox, error) {
	sb, err := m.GetSandbox(id)
	if err != nil {
		return nil, err
	}

	sb.Renew(duration)
	return sb, nil
}

func (m *Manager) Execute(ctx context.Context, req *ExecuteRequest) (*ExecuteResponse, error) {
	start := time.Now()

	command, err := m.resolveCommand(req)
	if err != nil {
		return &ExecuteResponse{
			Error: err.Error(),
		}, err
	}

	var sb *Sandbox
	var isEphemeral bool

	if req.SandboxID != "" {
		existing, err := m.GetSandbox(req.SandboxID)
		if err != nil {
			return &ExecuteResponse{
				Error: err.Error(),
			}, err
		}
		sb = existing
		sb.Touch()
	} else {
		// Ephemeral sandbox
		isEphemeral = true
		image := m.resolveImage(req.Image, req.Language)
		timeoutSec := int(m.timeout.Seconds())
		if req.Timeout > 0 {
			timeoutSec = req.Timeout
		}

		created, err := m.CreateSandbox(ctx, image, timeoutSec)
		if err != nil {
			return &ExecuteResponse{
				Error: fmt.Sprintf("failed to create sandbox: %v", err),
			}, err
		}
		sb = created
	}

	if isEphemeral {
		defer func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = m.DestroySandbox(cleanupCtx, sb.ID)
		}()
	}

	timeout := sb.timeout
	if req.Timeout > 0 {
		timeout = time.Duration(req.Timeout) * time.Second
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stdout, stderr, exitCode, err := sb.Run(execCtx, command, req.Env)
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

func (m *Manager) startJanitor(interval time.Duration) {
	ticker := time.NewTicker(interval)
	go func() {
		for {
			select {
			case <-ticker.C:
				m.cleanupExpired()
			case <-m.stopJanitor:
				ticker.Stop()
				return
			}
		}
	}()
}

func (m *Manager) cleanupExpired() {
	m.mu.Lock()
	now := time.Now()
	var toRemove []*Sandbox

	for _, sb := range m.sandboxes {
		sb.mu.RLock()
		if now.After(sb.ExpiresAt) {
			toRemove = append(toRemove, sb)
		}
		sb.mu.RUnlock()
	}

	for _, sb := range toRemove {
		delete(m.sandboxes, sb.ID)
	}
	m.mu.Unlock()

	for _, sb := range toRemove {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = sb.Destroy(ctx)
		cancel()
	}
}

func (m *Manager) ensureImage(ctx context.Context, image string) error {
	if strings.TrimSpace(image) == "" {
		return fmt.Errorf("image cannot be empty")
	}

	_, _, err := m.client.ImageInspectWithRaw(ctx, image)
	if err == nil {
		return nil
	}
	if !errdefs.IsNotFound(err) {
		return fmt.Errorf("failed to inspect image: %w", err)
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

func (m *Manager) resolveImage(requestImage, language string) string {
	if trimmed := strings.TrimSpace(requestImage); trimmed != "" {
		return trimmed
	}

	if mapped := defaultImageForLanguage(language); mapped != "" {
		return mapped
	}

	if trimmed := strings.TrimSpace(m.defaultImg); trimmed != "" {
		return trimmed
	}

	return fallbackImage
}

func (m *Manager) resolveCommand(req *ExecuteRequest) (string, error) {
	if trimmed := strings.TrimSpace(req.Command); trimmed != "" {
		return trimmed, nil
	}

	if strings.TrimSpace(req.Code) == "" {
		return "", fmt.Errorf("either command or code must be provided")
	}

	return commandForCode(req.Language, req.Code)
}

func defaultImageForLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "python", "py":
		return "python:3.11"
	case "node", "nodejs", "javascript", "js", "typescript", "ts":
		return "node:20"
	case "go", "golang":
		return "golang:1.22"
	case "bash", "sh", "shell":
		return "ubuntu:22.04"
	default:
		return ""
	}
}

func commandForCode(language, code string) (string, error) {
	lang := strings.ToLower(strings.TrimSpace(language))
	targetFile := "/tmp/code.sh"
	runner := "/bin/sh /tmp/code.sh"

	switch lang {
	case "", "bash", "sh", "shell":
		targetFile = "/tmp/code.sh"
		runner = "/bin/sh /tmp/code.sh"
	case "python", "py":
		targetFile = "/tmp/code.py"
		runner = "python3 /tmp/code.py"
	case "node", "nodejs", "javascript", "js", "typescript", "ts":
		targetFile = "/tmp/code.js"
		runner = "node /tmp/code.js"
	case "go", "golang":
		targetFile = "/tmp/main.go"
		runner = "go run /tmp/main.go"
	default:
		return "", fmt.Errorf("unsupported language for code execution: %s", language)
	}

	encodedCode := base64.StdEncoding.EncodeToString([]byte(code))
	return fmt.Sprintf("echo '%s' | base64 -d > %s && %s", encodedCode, targetFile, runner), nil
}

// Sandbox methods

func (s *Sandbox) Filesystem() *filesystem.FileOperation {
	return s.fs
}

func (s *Sandbox) Touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.LastActiveAt = time.Now()
	s.ExpiresAt = time.Now().Add(s.timeout)
}

func (s *Sandbox) Renew(extension time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.timeout = extension
	s.LastActiveAt = time.Now()
	s.ExpiresAt = time.Now().Add(extension)
}

func (s *Sandbox) ToInfo() *SandboxInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return &SandboxInfo{
		ID:           s.ID,
		ContainerID:  s.ContainerID,
		Image:        s.Image,
		Status:       s.Status,
		CreatedAt:    s.CreatedAt,
		LastActiveAt: s.LastActiveAt,
		ExpiresAt:    s.ExpiresAt,
		TimeoutSec:   int(s.timeout.Seconds()),
	}
}

func (s *Sandbox) Run(ctx context.Context, command string, env map[string]string) (string, string, int, error) {
	s.Touch()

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

		var inspectResp types.ContainerExecInspect
		for i := 0; i < 20; i++ {
			inspectResp, err = s.client.ContainerExecInspect(ctx, execID.ID)
			if err == nil && !inspectResp.Running {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}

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

func (s *Sandbox) RunStream(ctx context.Context, command string, env map[string]string, stdout, stderr io.Writer) (int, error) {
	s.Touch()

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
		return -1, fmt.Errorf("failed to create exec: %w", err)
	}

	resp, err := s.client.ContainerExecAttach(ctx, execID.ID, types.ExecStartCheck{})
	if err != nil {
		return -1, fmt.Errorf("failed to attach exec: %w", err)
	}
	defer resp.Close()

	type result struct {
		exitCode int
		err      error
	}

	resultChan := make(chan result, 1)
	go func() {
		if _, err := stdcopy.StdCopy(stdout, stderr, resp.Reader); err != nil {
			resultChan <- result{err: fmt.Errorf("failed to stream output: %w", err), exitCode: -1}
			return
		}

		var inspectResp types.ContainerExecInspect
		for i := 0; i < 20; i++ {
			inspectResp, err = s.client.ContainerExecInspect(ctx, execID.ID)
			if err == nil && !inspectResp.Running {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}

		if err != nil {
			resultChan <- result{err: fmt.Errorf("failed to inspect exec: %w", err), exitCode: -1}
			return
		}

		resultChan <- result{exitCode: inspectResp.ExitCode, err: nil}
	}()

	select {
	case <-ctx.Done():
		return 124, fmt.Errorf("execution timeout exceeded")
	case res := <-resultChan:
		return res.exitCode, res.err
	}
}

func (s *Sandbox) Destroy(ctx context.Context) error {
	s.mu.Lock()
	s.Status = "stopped"
	s.mu.Unlock()

	stopTimeout := 3
	if s.timeout > 0 && s.timeout < 3*time.Second {
		stopTimeout = int(s.timeout.Seconds())
	}

	err := s.client.ContainerStop(ctx, s.ContainerID, container.StopOptions{
		Timeout: &stopTimeout,
	})
	if err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("failed to stop container: %w", err)
	}

	err = s.client.ContainerRemove(ctx, s.ContainerID, types.ContainerRemoveOptions{
		Force: true,
	})
	if err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("failed to remove container: %w", err)
	}

	return nil
}
