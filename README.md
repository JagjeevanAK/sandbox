# Sandbox-Go (E2B Alternative in Go)

A lightweight, high-performance E2B alternative written in Go. Manage stateful sandboxes, execute arbitrary code, read and write files, and stream real-time output using a clean REST API and WebSockets.

---

## Features

- **Persistent & Ephemeral Sandboxes**: Create long-running isolated sandboxes or run quick one-shot scripts.
- **Complete Filesystem API**: Write files (with auto parent directory creation), read file contents, list directories, make directories (`mkdir -p`), stat files, and remove files.
- **Real-Time Streaming**: Interactive WebSocket support for live stdout/stderr streaming.
- **Security & Isolation**: Docker-based sandboxes with CPU/Memory limits, configurable network access, and isolated `/workspace` working directories.
- **Automatic Inactivity Cleanup**: Built-in background janitor auto-cleans expired sandboxes.
- **Heartbeat & Keep-Alive**: Easily renew sandbox leases while AI agents work.

---

## Prerequisites

- Go 1.21+
- Docker installed and running

---

## Installation & Running

```bash
cd sandbox-go
go mod download
go run main.go
```

Or build the binary:

```bash
go build -o sandbox-server main.go
./sandbox-server
```

---

## Configuration

Configure the server using environment variables:

| Environment Variable | Default | Description |
|----------------------|---------|-------------|
| `PORT` | `8080` | Port for the HTTP server |
| `DOCKER_HOST` | `""` | Docker daemon socket / host (uses default if unset) |
| `DEFAULT_IMAGE` | `ubuntu:22.04` | Default container base image |
| `DEFAULT_TIMEOUT` | `300` | Sandbox inactivity expiration in seconds (5 min) |
| `CLEANUP_INTERVAL` | `30` | Auto-reaper interval in seconds |
| `ENABLE_NETWORK` | `true` | Enable internet access in containers (`true`/`false`) |

---

## API Reference

### 1. Sandbox Lifecycle

#### Create Sandbox
```bash
POST /sandboxes
Content-Type: application/json

{
  "image": "ubuntu:22.04",
  "timeout": 300
}
```
**Response:**
```json
{
  "sandbox_id": "fba0e12a-7f72-47bb-a7a6-00fb91dbd060",
  "container_id": "8fbc923a10df...",
  "image": "ubuntu:22.04",
  "status": "running",
  "created_at": "2026-09-04T20:20:14Z",
  "expires_at": "2026-09-04T20:25:14Z",
  "timeout_seconds": 300
}
```

#### List Sandboxes
```bash
GET /sandboxes
```

#### Get Sandbox Details
```bash
GET /sandboxes/:id
```

#### Keep-Alive / Extend Timeout
```bash
POST /sandboxes/:id/keep-alive
Content-Type: application/json

{
  "duration_seconds": 600
}
```

#### Destroy Sandbox
```bash
DELETE /sandboxes/:id
```

---

### 2. Command Execution

#### Execute in Persistent Sandbox
```bash
POST /sandboxes/:id/execute
Content-Type: application/json

{
  "command": "python3 script.py",
  "env": {
    "ENV_VAR": "value"
  },
  "timeout": 30
}
```
**Response:**
```json
{
  "sandbox_id": "fba0e12a-7f72-47bb-a7a6-00fb91dbd060",
  "stdout": "Output text\n",
  "stderr": "",
  "exit_code": 0,
  "duration_ms": 45
}
```

#### One-Shot Execution (Ephemeral Sandbox)
```bash
POST /execute
Content-Type: application/json

{
  "command": "echo 'Hello World'",
  "image": "ubuntu:22.04"
}
```

---

### 3. Filesystem Operations

#### Write File
```bash
POST /sandboxes/:id/files
Content-Type: application/json

{
  "path": "/workspace/data/test.py",
  "content": "print('Hello from file!')"
}
```
*Note: Supports `"base64": true` for binary files.*

#### Read File
```bash
GET /sandboxes/:id/files/read?path=/workspace/data/test.py
```
*Add `&raw=true` to download raw bytes with `application/octet-stream`.*

#### List Directory Contents
```bash
GET /sandboxes/:id/files/list?path=/workspace
```

#### Create Directory
```bash
POST /sandboxes/:id/files/mkdir
Content-Type: application/json

{
  "path": "/workspace/my-folder/subfolder"
}
```

#### Delete File or Directory
```bash
DELETE /sandboxes/:id/files?path=/workspace/data/test.py
```

#### File Stat / Metadata
```bash
GET /sandboxes/:id/files/info?path=/workspace/data/test.py
```

---

### 4. Interactive WebSocket Streaming

Connect to `/sandboxes/:id/ws` to stream command outputs in real-time:

```bash
ws://localhost:8080/sandboxes/:id/ws
```

Send JSON messages:
```json
{
  "command": "for i in 1 2 3; do echo $i; sleep 1; done"
}
```

Receive real-time streamed chunks:
```json
{"type": "stdout", "data": "1\n"}
{"type": "stdout", "data": "2\n"}
{"type": "stdout", "data": "3\n"}
{"type": "exit", "exit_code": 0, "duration_ms": 3050}
```

---

## Running Example Client

Run the included end-to-end client to test the full lifecycle:

```bash
# In terminal 1:
go run main.go

# In terminal 2:
go run examples/client.go
```

## Running Tests

Run the complete test suite:

```bash
go test -v ./...
```
