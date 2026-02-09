package main

import (
	"log"
	"os"

	"github.com/sandbox-go/internal/api"
	"github.com/sandbox-go/internal/config"
)

func main() {
	cfg := config.LoadConfig()

	log.Printf("Starting Sandbox Server on port %s", cfg.Port)

	server := api.NewServer(cfg)
	if err := server.Run(); err != nil {
		log.Fatalf("Failed to start server: %v", err)
		os.Exit(1)
	}
}
