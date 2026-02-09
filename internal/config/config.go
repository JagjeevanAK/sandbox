package config

import (
	"os"
)

type Config struct {
	Port            string
	DockerHost      string
	DefaultTimeout  int
	MaxConcurrent   int
	EnableWebSocket bool
	DefaultImage    string
	MaxMemoryMB     int64
	MaxCPUs         int64
}

func LoadConfig() *Config {
	port := getEnv("PORT", "8080")
	dockerHost := getEnv("DOCKER_HOST", "")
	defaultImage := getEnv("DEFAULT_IMAGE", "ubuntu:22.04")

	return &Config{
		Port:            port,
		DockerHost:      dockerHost,
		DefaultTimeout:  300,
		MaxConcurrent:   10,
		EnableWebSocket: true,
		DefaultImage:    defaultImage,
		MaxMemoryMB:     512,
		MaxCPUs:         1,
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
