package config

import (
	"fmt"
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
	EnableNetwork   bool
	CleanupInterval int
}

func LoadConfig() *Config {
	port := getEnv("PORT", "8080")
	dockerHost := getEnv("DOCKER_HOST", "")
	defaultImage := getEnv("DEFAULT_IMAGE", "ubuntu:22.04")
	enableNetwork := getEnvBool("ENABLE_NETWORK", true)
	timeout := getEnvInt("DEFAULT_TIMEOUT", 300)
	cleanupInterval := getEnvInt("CLEANUP_INTERVAL", 30)

	return &Config{
		Port:            port,
		DockerHost:      dockerHost,
		DefaultTimeout:  timeout,
		MaxConcurrent:   10,
		EnableWebSocket: true,
		DefaultImage:    defaultImage,
		MaxMemoryMB:     512,
		MaxCPUs:         1,
		EnableNetwork:   enableNetwork,
		CleanupInterval: cleanupInterval,
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		var result int
		if _, err := fmt.Sscanf(value, "%d", &result); err == nil {
			return result
		}
	}
	return defaultValue
}

func getEnvBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		return value == "true" || value == "1" || value == "yes"
	}
	return defaultValue
}
