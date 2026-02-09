package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type ExecuteRequest struct {
	Command  string            `json:"command"`
	Language string            `json:"language"`
	Timeout  int               `json:"timeout,omitempty"`
	Image    string            `json:"image,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
}

type ExecuteResponse struct {
	SandboxID string `json:"sandbox_id"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exit_code"`
	Error     string `json:"error,omitempty"`
	Duration  int64  `json:"duration_ms"`
}

func main() {
	baseURL := "http://localhost:8080"

	fmt.Println("Example 1: Execute Python code")
	executePython(baseURL)

	fmt.Println("\nExample 2: Execute Node.js code")
	executeNode(baseURL)

	fmt.Println("\nExample 3: Execute with environment variables")
	executeWithEnv(baseURL)
}

func executePython(baseURL string) {
	req := ExecuteRequest{
		Command:  "python3 -c 'print(\"Hello from Python!\"); print(2+2)'",
		Language: "python",
		Image:    "python:3.11-alpine",
		Timeout:  30,
	}

	resp := executeRequest(baseURL, req)
	printResponse(resp)
}

func executeNode(baseURL string) {
	req := ExecuteRequest{
		Command:  "node -e 'console.log(\"Hello from Node.js!\"); console.log(2+2)'",
		Language: "javascript",
		Image:    "node:20-alpine",
		Timeout:  30,
	}

	resp := executeRequest(baseURL, req)
	printResponse(resp)
}

func executeWithEnv(baseURL string) {
	req := ExecuteRequest{
		Command:  "echo \"Name: $NAME, Age: $AGE\"",
		Language: "bash",
		Timeout:  10,
		Env: map[string]string{
			"NAME": "Sandbox",
			"AGE":  "1",
		},
	}

	resp := executeRequest(baseURL, req)
	printResponse(resp)
}

func executeRequest(baseURL string, req ExecuteRequest) *ExecuteResponse {
	jsonData, err := json.Marshal(req)
	if err != nil {
		fmt.Printf("Error marshaling request: %v\n", err)
		return nil
	}

	resp, err := http.Post(baseURL+"/execute", "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		fmt.Printf("Error making request: %v\n", err)
		return nil
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Printf("Error reading response: %v\n", err)
		return nil
	}

	var execResp ExecuteResponse
	if err := json.Unmarshal(body, &execResp); err != nil {
		fmt.Printf("Error unmarshaling response: %v\n", err)
		return nil
	}

	return &execResp
}

func printResponse(resp *ExecuteResponse) {
	if resp == nil {
		return
	}

	fmt.Printf("Sandbox ID: %s\n", resp.SandboxID)
	fmt.Printf("Exit Code: %d\n", resp.ExitCode)
	fmt.Printf("Duration: %dms\n", resp.Duration)

	if resp.Error != "" {
		fmt.Printf("Error: %s\n", resp.Error)
	}

	if resp.Stdout != "" {
		fmt.Printf("Stdout:\n%s\n", resp.Stdout)
	}

	if resp.Stderr != "" {
		fmt.Printf("Stderr:\n%s\n", resp.Stderr)
	}
}
