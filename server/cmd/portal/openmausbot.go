package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"morde/server/internal/app"
	"morde/server/internal/gateway"
)

type openMausBotMessageQueueWorker struct {
	service *app.OpenMausBotService
	logger  *zap.Logger
}

func newOpenMausBotMessageQueueWorker(service *app.OpenMausBotService, logger *zap.Logger) *openMausBotMessageQueueWorker {
	if service == nil {
		return nil
	}
	return &openMausBotMessageQueueWorker{service: service, logger: logger}
}

func (worker *openMausBotMessageQueueWorker) Run(ctx context.Context) error {
	if worker == nil || worker.service == nil {
		return nil
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		found, err := worker.service.DispatchNextConversationMessage(ctx)
		if err != nil {
			if worker.logger != nil {
				worker.logger.Warn("OpenMausBot message queue dispatch failed", zap.Error(err))
			}
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
			}
			continue
		}
		if found {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

const (
	openMausBotProjectRootEnv  = "MORDE_OPENMAUSBOT_PROJECT_ROOT"
	openMausBotInstanceRootEnv = "MORDE_OPENMAUSBOT_INSTANCE_ROOT"
	openMausBotNodeEnv         = "MORDE_OPENMAUSBOT_NODE"
)

func newOpenMausBotRuntimeManager(logger *zap.Logger, configPath, modelGatewayURL string,
	modelCatalogForUser func(userID string) ([]app.OpenMausBotModelCatalogEntry, error)) *gateway.OpenMausBotManager {
	projectRoot := strings.TrimSpace(os.Getenv(openMausBotProjectRootEnv))
	if projectRoot == "" {
		projectRoot = findOpenMausBotProjectRoot(configPath)
	}
	if projectRoot == "" {
		if logger != nil {
			logger.Warn("OpenMausBot runtime is unavailable: project runtime files were not found")
		}
		return nil
	}
	projectRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		if logger != nil {
			logger.Warn("OpenMausBot runtime is unavailable: project root is invalid", zap.Error(err))
		}
		return nil
	}
	dataRoot := strings.TrimSpace(os.Getenv(openMausBotInstanceRootEnv))
	if dataRoot == "" {
		dataRoot = filepath.Join(projectRoot, ".local", "morde2", "openmausbot-instances")
	}
	legacyDataRoot := filepath.Join(projectRoot, ".local", "morde2", "openmausbot")
	if samePath(dataRoot, legacyDataRoot) {
		if logger != nil {
			logger.Warn("OpenMausBot runtime is unavailable: the legacy single-instance data directory cannot be reused")
		}
		return nil
	}
	manager, err := gateway.NewOpenMausBotManager(gateway.OpenMausBotManagerOptions{
		ProjectRoot:         projectRoot,
		DataRoot:            dataRoot,
		NodeBinary:          strings.TrimSpace(os.Getenv(openMausBotNodeEnv)),
		StartupTimeout:      20 * time.Second,
		ModelGatewayURL:     modelGatewayURL,
		ModelCatalogForUser: modelCatalogForUser,
	})
	if err != nil {
		if logger != nil {
			logger.Warn("OpenMausBot runtime manager is unavailable", zap.Error(err))
		}
		return nil
	}
	return manager
}

func openMausBotModelGatewayURL(apiListen string) (string, error) {
	host, portText, err := net.SplitHostPort(strings.TrimSpace(apiListen))
	if err != nil {
		return "", errors.New("API listen address must have an explicit port")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", errors.New("API listen port must be a fixed TCP port")
	}
	loopback := "127.0.0.1"
	switch host {
	case "", "0.0.0.0":
	case "::", "[::]":
		loopback = "::1"
	case "localhost":
		// The OpenMausBot manager accepts numeric loopback addresses only.
		loopback = "127.0.0.1"
	default:
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return "", errors.New("API listener must be loopback or wildcard for the local model gateway")
		}
		loopback = host
	}
	return "http://" + net.JoinHostPort(loopback, portText) + "/api/model/v1", nil
}

func findOpenMausBotProjectRoot(configPath string) string {
	starts := []string{}
	if configPath != "" {
		starts = append(starts, filepath.Dir(configPath))
	}
	if workingDir, err := os.Getwd(); err == nil {
		starts = append(starts, workingDir)
	}
	if executable, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(executable))
	}
	for _, start := range starts {
		absolute, err := filepath.Abs(start)
		if err != nil {
			continue
		}
		for current := absolute; ; current = filepath.Dir(current) {
			if isOpenMausBotProjectRoot(current) {
				return current
			}
			parent := filepath.Dir(current)
			if parent == current {
				break
			}
		}
	}
	return ""
}

func isOpenMausBotProjectRoot(path string) bool {
	for _, required := range []string{
		filepath.Join("scripts", "start-openmausbot.mjs"),
		filepath.Join("runtime", "openmausbot", "server", "index.ts"),
	} {
		info, err := os.Stat(filepath.Join(path, required))
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func samePath(left, right string) bool {
	leftAbs, leftErr := filepath.Abs(left)
	rightAbs, rightErr := filepath.Abs(right)
	return leftErr == nil && rightErr == nil && filepath.Clean(leftAbs) == filepath.Clean(rightAbs)
}
