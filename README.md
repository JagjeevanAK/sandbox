# Sandbox-Go

A lightweight E2B alternative written in Go. Execute code in isolated Docker containers with a simple REST API.

## Features

- 🚀 Fast execution of arbitrary code in isolated Docker containers
- 🔒 Secure sandboxing with resource limits (CPU, memory)
- 🌐 REST API and WebSocket support
- 📁 Filesystem operations (read/write files to containers)
- 🐳 Docker-based isolation
- ⚙️ Configurable timeouts, images, and resource limits

## Prerequisites

- Go 1.21+
- Docker installed and running

## Installation

```bash
cd sandbox-go
go mod download
go build -o sandbox-server
```

## Configuration

Environment variables:

- `PORT` - Server port (default: 8080)
- `DOCKER_HOST` - Docker host (default: uses local Docker)
- `DEFAULT_IMAGE` - Default container image (default: ubuntu:22.04)

## Running

```bash
./sandbox-server
```

Or with custom configuration:

```bash
PORT=3000 DEFAULT_IMAGE=python:3.11 ./sandbox-server
```

## API Endpoints

### Health Check

```bash
GET /health
```

### Execute Code

```bash
POST /execute
Content-Type: application/json

{
  "command": "echo 'Hello, World!'",
  "language": "bash",
  "timeout": 30,
  "env": {
    "KEY": "value"
  }
}
```

Response:
```json
{
  "sandbox_id": "uuid",
  "stdout": "Hello, World!\n",
  "stderr": "",
  "exit_code": 0,
  "duration_ms": 123
}
```

### Create Sandbox

```bash
POST /sandbox/create
Content-Type: application/json

{
  "image": "python:3.11"
}
```

### WebSocket Execution

```bash
GET /ws/execute
```

Connect via WebSocket and send JSON messages:

```json
{
  "command": "python3 -c 'print(2+2)'",
  "language": "python"
}
```

## Usage Examples

### Execute Python Code

```bash
curl -X POST http://localhost:8080/execute \
  -H "Content-Type: application/json" \
  -d '{
    "command": "python3 -c \"print(2 + 2)\"",
    "image": "python:3.11"
  }'
```

### Execute Node.js Code

```bash
curl -X POST http://localhost:8080/execute \
  -H "Content-Type: application/json" \
  -d '{
    "command": "node -e \"console.log(2 + 2)\"",
    "image": "node:20"
  }'
```

### Execute Bash Script

```bash
curl -X POST http://localhost:8080/execute \
  -H "Content-Type: application/json" \
  -d '{
    "command": "ls -la && pwd",
    "timeout": 10
  }'
```

## Architecture

- **main.go** - Entry point
- **internal/config** - Configuration management
- **internal/sandbox** - Core sandbox execution logic
- **internal/api** - HTTP API and WebSocket handlers
- **internal/filesystem** - File operations in containers

## Security

- Containers run with no network access by default
- Resource limits enforced (CPU, memory)
- Automatic container cleanup
- Execution timeouts

## License

MIT
