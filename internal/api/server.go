package api

import (
	"encoding/base64"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/sandbox-go/internal/config"
	"github.com/sandbox-go/internal/sandbox"
)

type Server struct {
	config  *config.Config
	manager *sandbox.Manager
	router  *gin.Engine
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

type wsWriter struct {
	conn       *websocket.Conn
	streamType string
	mu         *sync.Mutex
}

func (w *wsWriter) Write(p []byte) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	err = w.conn.WriteJSON(gin.H{
		"type": w.streamType,
		"data": string(p),
	})
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func NewServer(cfg *config.Config) *Server {
	manager, err := sandbox.NewManager(
		cfg.DockerHost,
		cfg.DefaultImage,
		cfg.DefaultTimeout,
		cfg.MaxMemoryMB,
		cfg.MaxCPUs,
		cfg.EnableNetwork,
		cfg.CleanupInterval,
	)
	if err != nil {
		log.Fatalf("Failed to create sandbox manager: %v", err)
	}

	router := gin.Default()

	server := &Server{
		config:  cfg,
		manager: manager,
		router:  router,
	}

	server.setupRoutes()
	return server
}

func (s *Server) GetManager() *sandbox.Manager {
	return s.manager
}

func (s *Server) GetRouter() *gin.Engine {
	return s.router
}

func (s *Server) setupRoutes() {
	s.router.GET("/health", s.handleHealth)

	// One-shot execution (backwards compatible)
	s.router.POST("/execute", s.handleExecute)

	// Sandboxes Lifecycle
	s.router.POST("/sandboxes", s.handleCreateSandbox)
	s.router.POST("/sandbox/create", s.handleCreateSandbox)
	s.router.GET("/sandboxes", s.handleListSandboxes)
	s.router.GET("/sandboxes/:id", s.handleGetSandbox)
	s.router.DELETE("/sandboxes/:id", s.handleDestroySandbox)
	s.router.POST("/sandboxes/:id/keep-alive", s.handleKeepAlive)

	// Persistent Sandbox Command Execution
	s.router.POST("/sandboxes/:id/execute", s.handleExecuteInSandbox)

	// Filesystem API
	s.router.POST("/sandboxes/:id/files", s.handleWriteFile)
	s.router.GET("/sandboxes/:id/files/read", s.handleReadFile)
	s.router.GET("/sandboxes/:id/files/list", s.handleListFiles)
	s.router.POST("/sandboxes/:id/files/mkdir", s.handleMakeDir)
	s.router.DELETE("/sandboxes/:id/files", s.handleRemoveFile)
	s.router.GET("/sandboxes/:id/files/info", s.handleStatFile)

	// WebSocket support
	if s.config.EnableWebSocket {
		s.router.GET("/ws/execute", s.handleWebSocketExecute)
		s.router.GET("/sandboxes/:id/ws", s.handleSandboxWebSocket)
	}
}

func (s *Server) handleHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "healthy",
		"time":   time.Now().Unix(),
	})
}

func (s *Server) handleExecute(c *gin.Context) {
	var req sandbox.ExecuteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	resp, err := s.manager.Execute(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, resp)
		return
	}

	c.JSON(http.StatusOK, resp)
}

func (s *Server) handleCreateSandbox(c *gin.Context) {
	var req struct {
		Image   string `json:"image"`
		Timeout int    `json:"timeout"`
	}

	if err := c.ShouldBindJSON(&req); err != nil && c.Request.ContentLength > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	sb, err := s.manager.CreateSandbox(c.Request.Context(), req.Image, req.Timeout)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, sb.ToInfo())
}

func (s *Server) handleListSandboxes(c *gin.Context) {
	sandboxes := s.manager.ListSandboxes()
	c.JSON(http.StatusOK, gin.H{
		"sandboxes": sandboxes,
		"count":     len(sandboxes),
	})
}

func (s *Server) handleGetSandbox(c *gin.Context) {
	id := c.Param("id")
	sb, err := s.manager.GetSandbox(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, sb.ToInfo())
}

func (s *Server) handleDestroySandbox(c *gin.Context) {
	id := c.Param("id")
	if err := s.manager.DestroySandbox(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":     "destroyed",
		"sandbox_id": id,
	})
}

func (s *Server) handleKeepAlive(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		DurationSeconds int `json:"duration_seconds"`
	}
	_ = c.ShouldBindJSON(&req)

	duration := time.Duration(s.config.DefaultTimeout) * time.Second
	if req.DurationSeconds > 0 {
		duration = time.Duration(req.DurationSeconds) * time.Second
	}

	sb, err := s.manager.RenewSandbox(id, duration)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, sb.ToInfo())
}

func (s *Server) handleExecuteInSandbox(c *gin.Context) {
	id := c.Param("id")
	var req sandbox.ExecuteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	req.SandboxID = id
	resp, err := s.manager.Execute(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, resp)
		return
	}

	c.JSON(http.StatusOK, resp)
}

func (s *Server) handleWriteFile(c *gin.Context) {
	id := c.Param("id")
	sb, err := s.manager.GetSandbox(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	var req struct {
		Path     string `json:"path" binding:"required"`
		Content  string `json:"content"`
		IsBase64 bool   `json:"base64"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var contentBytes []byte
	if req.IsBase64 {
		decoded, err := base64.StdEncoding.DecodeString(req.Content)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("invalid base64 content: %v", err)})
			return
		}
		contentBytes = decoded
	} else {
		contentBytes = []byte(req.Content)
	}

	if err := sb.Filesystem().WriteFile(c.Request.Context(), req.Path, contentBytes); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	sb.Touch()
	c.JSON(http.StatusOK, gin.H{
		"status": "success",
		"path":   req.Path,
		"size":   len(contentBytes),
	})
}

func (s *Server) handleReadFile(c *gin.Context) {
	id := c.Param("id")
	sb, err := s.manager.GetSandbox(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	path := c.Query("path")
	if path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path query parameter is required"})
		return
	}

	content, err := sb.Filesystem().ReadFile(c.Request.Context(), path)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	sb.Touch()
	if c.Query("raw") == "true" {
		c.Data(http.StatusOK, "application/octet-stream", content)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"path":    path,
		"content": string(content),
		"size":    len(content),
	})
}

func (s *Server) handleListFiles(c *gin.Context) {
	id := c.Param("id")
	sb, err := s.manager.GetSandbox(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	path := c.DefaultQuery("path", "/workspace")
	files, err := sb.Filesystem().ListFiles(c.Request.Context(), path)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	sb.Touch()
	c.JSON(http.StatusOK, gin.H{
		"path":    path,
		"entries": files,
		"count":   len(files),
	})
}

func (s *Server) handleMakeDir(c *gin.Context) {
	id := c.Param("id")
	sb, err := s.manager.GetSandbox(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	var req struct {
		Path string `json:"path" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := sb.Filesystem().MakeDir(c.Request.Context(), req.Path); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	sb.Touch()
	c.JSON(http.StatusOK, gin.H{
		"status": "success",
		"path":   req.Path,
	})
}

func (s *Server) handleRemoveFile(c *gin.Context) {
	id := c.Param("id")
	sb, err := s.manager.GetSandbox(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	path := c.Query("path")
	if path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path query parameter is required"})
		return
	}

	if err := sb.Filesystem().Remove(c.Request.Context(), path); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	sb.Touch()
	c.JSON(http.StatusOK, gin.H{
		"status": "removed",
		"path":   path,
	})
}

func (s *Server) handleStatFile(c *gin.Context) {
	id := c.Param("id")
	sb, err := s.manager.GetSandbox(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	path := c.Query("path")
	if path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path query parameter is required"})
		return
	}

	stat, err := sb.Filesystem().Stat(c.Request.Context(), path)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	sb.Touch()
	c.JSON(http.StatusOK, stat)
}

func (s *Server) handleSandboxWebSocket(c *gin.Context) {
	id := c.Param("id")
	sb, err := s.manager.GetSandbox(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	var writeMu sync.Mutex
	stdoutWriter := &wsWriter{conn: conn, streamType: "stdout", mu: &writeMu}
	stderrWriter := &wsWriter{conn: conn, streamType: "stderr", mu: &writeMu}

	for {
		var req sandbox.ExecuteRequest
		if err := conn.ReadJSON(&req); err != nil {
			log.Printf("WebSocket read error: %v", err)
			break
		}

		start := time.Now()
		exitCode, err := sb.RunStream(c.Request.Context(), req.Command, req.Env, stdoutWriter, stderrWriter)
		duration := time.Since(start).Milliseconds()

		msg := gin.H{
			"type":        "exit",
			"exit_code":   exitCode,
			"duration_ms": duration,
		}
		if err != nil {
			msg["error"] = err.Error()
		}

		writeMu.Lock()
		writeErr := conn.WriteJSON(msg)
		writeMu.Unlock()
		if writeErr != nil {
			log.Printf("WebSocket write error: %v", writeErr)
			break
		}
	}
}

func (s *Server) handleWebSocketExecute(c *gin.Context) {
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	for {
		var req sandbox.ExecuteRequest
		if err := conn.ReadJSON(&req); err != nil {
			log.Printf("WebSocket read error: %v", err)
			break
		}

		resp, err := s.manager.Execute(c.Request.Context(), &req)
		if err != nil {
			_ = conn.WriteJSON(gin.H{"error": err.Error()})
			continue
		}

		if err := conn.WriteJSON(resp); err != nil {
			log.Printf("WebSocket write error: %v", err)
			break
		}
	}
}

func (s *Server) Run() error {
	return s.router.Run(fmt.Sprintf(":%s", s.config.Port))
}
