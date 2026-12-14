package api

import (
	"context"
	"net"
	"strings"

	"morde/server/internal/app"
)

type OpenMausBotModelCapabilityVerifier interface {
	Verify(context.Context, string) (app.OpenMausBotModelCapability, error)
	Bind(context.Context, string, string, string) (app.OpenMausBotModelCapability, error)
}

type OpenMausBotModelExecutionVerifier interface {
	OpenMausBotModelExecution(context.Context, app.OpenMausBotModelCapability) (string, string, error)
}

func localOpenMausBotModelRequest(remoteAddr string, forwarded bool) bool {
	if forwarded {
		return false
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isOpenMausBotModelCapabilityAuthorization(value string) bool {
	parts := strings.Fields(value)
	return len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") &&
		strings.HasPrefix(parts[1], app.OpenMausBotModelCapabilityPrefix)
}
