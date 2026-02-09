package api

import (
	"fmt"
	"log"
	"net/http"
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

func NewServer(cfg *config.Config) *Server {
	manager, err := sandbox.NewManager(
		cfg.DockerHost,
		cfg.DefaultImage,
		cfg.DefaultTimeout,
		cfg.MaxMemoryMB,
		cfg.MaxCPUs,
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

func (s *Server) setupRoutes() {
	s.router.GET("/health", s.handleHealth)
	s.router.POST("/execute", s.handleExecute)
	s.router.POST("/sandbox/create", s.handleCreateSandbox)

	if s.config.EnableWebSocket {
		s.router.GET("/ws/execute", s.handleWebSocketExecute)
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
		Image string `json:"image"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	sb, err := s.manager.CreateSandbox(c.Request.Context(), req.Image)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"sandbox_id":   sb.ID,
		"container_id": sb.ContainerID,
		"image":        sb.Image,
	})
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
			conn.WriteJSON(gin.H{"error": err.Error()})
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
