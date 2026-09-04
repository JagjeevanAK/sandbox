package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type ExecuteRequest struct {
	SandboxID string            `json:"sandbox_id,omitempty"`
	Command   string            `json:"command"`
	Language  string            `json:"language,omitempty"`
	Timeout   int               `json:"timeout,omitempty"`
	Image     string            `json:"image,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

type ExecuteResponse struct {
	SandboxID string `json:"sandbox_id"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exit_code"`
	Error     string `json:"error,omitempty"`
	Duration  int64  `json:"duration_ms"`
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

func main() {
	baseURL := "http://localhost:8080"

	fmt.Println("Starting sandbox client demonstration")

	// 1. Health check
	fmt.Println("\nChecking server status...")
	checkHealth(baseURL)

	// 2. One-shot execution
	fmt.Println("\nRunning one-shot command...")
	oneShotReq := ExecuteRequest{
		Command:  "echo 'Hello from ephemeral sandbox'",
		Language: "bash",
		Image:    "ubuntu:22.04",
	}
	resp := postJSON[ExecuteResponse](baseURL+"/execute", oneShotReq)
	printResponse(resp)

	// 3. Create persistent sandbox
	fmt.Println("\nCreating persistent sandbox (python:3.11)...")
	createReq := map[string]interface{}{
		"image":   "python:3.11",
		"timeout": 300,
	}
	sb := postJSON[SandboxInfo](baseURL+"/sandboxes", createReq)
	if sb == nil {
		fmt.Println("Error: failed to create sandbox")
		return
	}
	fmt.Printf("Sandbox ready: id=%s image=%s status=%s timeout=%ds\n", sb.ID, sb.Image, sb.Status, sb.TimeoutSec)

	// Clean up sandbox upon exit
	defer func() {
		fmt.Printf("\nTerminating sandbox %s...\n", sb.ID)
		req, _ := http.NewRequest("DELETE", baseURL+"/sandboxes/"+sb.ID, nil)
		http.DefaultClient.Do(req)
		fmt.Println("Sandbox terminated.")
	}()

	// 4. Write script to container filesystem
	fmt.Println("\nWriting data processing script...")
	pythonScript := `
import json

payload = {"status": "ok", "items": [1, 2, 3, 4], "processed_by": "sandbox-go"}
with open("/workspace/data/summary.txt", "w") as f:
    f.write(f"Items processed: {len(payload['items'])}, status: {payload['status']}\n")

print("Processing complete.")
`
	writeFile(baseURL, sb.ID, "/workspace/data/script.py", strings.TrimSpace(pythonScript))

	// 5. Execute script in the persistent sandbox
	fmt.Println("\nExecuting script inside persistent sandbox...")
	execInSandboxReq := ExecuteRequest{
		Command: "python3 /workspace/data/script.py",
	}
	execResp := postJSON[ExecuteResponse](baseURL+"/sandboxes/"+sb.ID+"/execute", execInSandboxReq)
	printResponse(execResp)

	// 6. Read the generated output back
	fmt.Println("\nReading generated output...")
	readFile(baseURL, sb.ID, "/workspace/data/summary.txt")

	// 7. List files in workspace
	fmt.Println("\nListing files in /workspace/data...")
	listFiles(baseURL, sb.ID, "/workspace/data")

	fmt.Println("\nDemonstration finished successfully.")
}

func checkHealth(baseURL string) {
	resp, err := http.Get(baseURL + "/health")
	if err != nil {
		fmt.Printf("Health check failed: %v\n", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	fmt.Printf("Server response: %s\n", string(body))
}

func writeFile(baseURL, sandboxID, path, content string) {
	payload := map[string]interface{}{
		"path":    path,
		"content": content,
	}
	resp := postJSON[map[string]interface{}](baseURL+"/sandboxes/"+sandboxID+"/files", payload)
	if resp != nil {
		fmt.Printf("Wrote file to %s (%d bytes)\n", path, len(content))
	}
}

func readFile(baseURL, sandboxID, path string) {
	resp, err := http.Get(fmt.Sprintf("%s/sandboxes/%s/files/read?path=%s", baseURL, sandboxID, path))
	if err != nil {
		fmt.Printf("Failed to read file: %v\n", err)
		return
	}
	defer resp.Body.Close()
	var result struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	json.NewDecoder(resp.Body).Decode(&result)
	fmt.Printf("Content of %s:\n%s\n", result.Path, result.Content)
}

func listFiles(baseURL, sandboxID, path string) {
	resp, err := http.Get(fmt.Sprintf("%s/sandboxes/%s/files/list?path=%s", baseURL, sandboxID, path))
	if err != nil {
		fmt.Printf("Failed to list files: %v\n", err)
		return
	}
	defer resp.Body.Close()
	var result struct {
		Path    string `json:"path"`
		Entries []struct {
			Name  string `json:"name"`
			IsDir bool   `json:"is_dir"`
			Size  int64  `json:"size"`
		} `json:"entries"`
	}
	json.NewDecoder(resp.Body).Decode(&result)
	for _, entry := range result.Entries {
		typeStr := "FILE"
		if entry.IsDir {
			typeStr = "DIR "
		}
		fmt.Printf(" - [%s] %s (%d bytes)\n", typeStr, entry.Name, entry.Size)
	}
}

func postJSON[T any](url string, body interface{}) *T {
	data, err := json.Marshal(body)
	if err != nil {
		fmt.Printf("Failed to encode request body: %v\n", err)
		return nil
	}

	resp, err := http.Post(url, "application/json", bytes.NewBuffer(data))
	if err != nil {
		fmt.Printf("HTTP request to %s failed: %v\n", url, err)
		return nil
	}
	defer resp.Body.Close()

	var result T
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		fmt.Printf("Failed to decode response from %s: %v\n", url, err)
		return nil
	}
	return &result
}

func printResponse(resp *ExecuteResponse) {
	if resp == nil {
		return
	}
	fmt.Printf("  Sandbox:  %s\n", resp.SandboxID)
	fmt.Printf("  ExitCode: %d\n", resp.ExitCode)
	fmt.Printf("  Duration: %dms\n", resp.Duration)
	if resp.Error != "" {
		fmt.Printf("  Error:    %s\n", resp.Error)
	}
	if resp.Stdout != "" {
		fmt.Printf("  Stdout:   %s", resp.Stdout)
	}
	if resp.Stderr != "" {
		fmt.Printf("  Stderr:   %s", resp.Stderr)
	}
}
