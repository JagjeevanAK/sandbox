package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sandbox-go/internal/config"
	"github.com/sandbox-go/internal/sandbox"
)

func setupTestServer(t *testing.T) *Server {
	cfg := &config.Config{
		Port:            "8080",
		DockerHost:      "",
		DefaultTimeout:  60,
		MaxConcurrent:   10,
		EnableWebSocket: true,
		DefaultImage:    "ubuntu:22.04",
		MaxMemoryMB:     512,
		MaxCPUs:         1,
		EnableNetwork:   true,
		CleanupInterval: 60,
	}
	return NewServer(cfg)
}

func TestE2EWorkflow(t *testing.T) {
	server := setupTestServer(t)
	defer server.GetManager().Close()

	// 1. Health check
	{
		req, _ := http.NewRequest("GET", "/health", nil)
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("Health check failed, status: %d", w.Code)
		}
	}

	// 2. Create sandbox
	var sandboxID string
	{
		createBody := map[string]interface{}{
			"image":   "ubuntu:22.04",
			"timeout": 120,
		}
		bodyBytes, _ := json.Marshal(createBody)
		req, _ := http.NewRequest("POST", "/sandboxes", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Create sandbox failed, status: %d, body: %s", w.Code, w.Body.String())
		}

		var info sandbox.SandboxInfo
		if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
			t.Fatalf("Failed to parse create response: %v", err)
		}
		if info.ID == "" {
			t.Fatalf("Expected sandbox ID, got empty")
		}
		sandboxID = info.ID
		t.Logf("Created sandbox ID: %s", sandboxID)
	}

	// Ensure cleanup at end of test
	defer func() {
		req, _ := http.NewRequest("DELETE", "/sandboxes/"+sandboxID, nil)
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)
	}()

	// 3. List sandboxes
	{
		req, _ := http.NewRequest("GET", "/sandboxes", nil)
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("List sandboxes failed, status: %d", w.Code)
		}
		var listResp struct {
			Sandboxes []*sandbox.SandboxInfo `json:"sandboxes"`
			Count     int                    `json:"count"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
			t.Fatalf("Failed to parse list response: %v", err)
		}
		if listResp.Count < 1 {
			t.Fatalf("Expected at least 1 sandbox, got %d", listResp.Count)
		}
	}

	// 4. Get specific sandbox
	{
		req, _ := http.NewRequest("GET", "/sandboxes/"+sandboxID, nil)
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("Get sandbox failed, status: %d", w.Code)
		}
	}

	// 5. Write a script to the sandbox
	{
		scriptContent := "echo 'E2B Sandbox Running!' > /workspace/output.txt\ncat /workspace/output.txt\n"
		writeReq := map[string]interface{}{
			"path":    "/workspace/run.sh",
			"content": scriptContent,
		}
		writeBytes, _ := json.Marshal(writeReq)
		req, _ := http.NewRequest("POST", "/sandboxes/"+sandboxID+"/files", bytes.NewBuffer(writeBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Write file failed, status: %d, body: %s", w.Code, w.Body.String())
		}
	}

	// 6. Execute the script in the persistent sandbox
	{
		execReq := map[string]interface{}{
			"command": "chmod +x /workspace/run.sh && /workspace/run.sh",
		}
		execBytes, _ := json.Marshal(execReq)
		req, _ := http.NewRequest("POST", "/sandboxes/"+sandboxID+"/execute", bytes.NewBuffer(execBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Execute failed, status: %d, body: %s", w.Code, w.Body.String())
		}

		var execResp sandbox.ExecuteResponse
		if err := json.Unmarshal(w.Body.Bytes(), &execResp); err != nil {
			t.Fatalf("Failed to parse exec response: %v", err)
		}
		if execResp.ExitCode != 0 {
			t.Fatalf("Expected exit code 0, got %d, stderr: %s", execResp.ExitCode, execResp.Stderr)
		}
		if execResp.Stdout != "E2B Sandbox Running!\n" {
			t.Fatalf("Unexpected stdout: %q", execResp.Stdout)
		}
	}

	// 7. Read the generated output file
	{
		req, _ := http.NewRequest("GET", "/sandboxes/"+sandboxID+"/files/read?path=/workspace/output.txt", nil)
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Read file failed, status: %d, body: %s", w.Code, w.Body.String())
		}

		var readResp struct {
			Content string `json:"content"`
			Path    string `json:"path"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &readResp); err != nil {
			t.Fatalf("Failed to parse read response: %v", err)
		}
		if readResp.Content != "E2B Sandbox Running!\n" {
			t.Fatalf("Unexpected file content: %q", readResp.Content)
		}
	}

	// 8. List files in /workspace
	{
		req, _ := http.NewRequest("GET", "/sandboxes/"+sandboxID+"/files/list?path=/workspace", nil)
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("List files failed, status: %d, body: %s", w.Code, w.Body.String())
		}
	}

	// 9. Keep-alive / renew
	{
		keepAliveBody := map[string]interface{}{
			"duration_seconds": 180,
		}
		b, _ := json.Marshal(keepAliveBody)
		req, _ := http.NewRequest("POST", "/sandboxes/"+sandboxID+"/keep-alive", bytes.NewBuffer(b))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Keep-alive failed, status: %d, body: %s", w.Code, w.Body.String())
		}
	}

	// 10. Destroy sandbox
	{
		req, _ := http.NewRequest("DELETE", "/sandboxes/"+sandboxID, nil)
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Destroy failed, status: %d, body: %s", w.Code, w.Body.String())
		}
	}

	// 11. One-shot execute test
	{
		oneShotReq := map[string]interface{}{
			"command":  "echo 'One-shot execution works!'",
			"language": "bash",
			"image":    "ubuntu:22.04",
		}
		b, _ := json.Marshal(oneShotReq)
		req, _ := http.NewRequest("POST", "/execute", bytes.NewBuffer(b))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.GetRouter().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("One-shot execute failed, status: %d, body: %s", w.Code, w.Body.String())
		}
	}
}
