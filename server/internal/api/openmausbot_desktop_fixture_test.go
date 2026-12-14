package api

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"morde/server/internal/domain/identity"
)

// An opt-in, loopback-only synthetic Morde login for testing the real desktop
// client and the real OpenMausBot instance without accessing a user's account.
func TestOpenMausBotDesktopFixture(t *testing.T) {
	if os.Getenv("MORDE_OMB_DESKTOP_FIXTURE") != "1" {
		t.Skip("desktop fixture is opt-in")
	}
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	var failures atomic.Int32
	router.Use(func(c *gin.Context) {
		c.Next()
		if c.Writer.Status() >= 400 && failures.Add(1) <= 30 {
			fmt.Printf("fixture HTTP %d %s %s\n", c.Writer.Status(), c.Request.Method, c.Request.URL.Path)
		}
	})
	router.Use(func(c *gin.Context) {
		c.Set(principalKey, identity.Principal{UserID: "u1234567", Kind: identity.KindSession})
		c.Next()
	})
	router.GET("/api/capabilities", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"service_instance_id": "12345678-1234-4234-8234-123456789abc", "api_version": "1", "hub_version": nil,
			"event_version": nil, "minimum_client_version": nil, "default_max_request_bytes": 1048576,
			"supported_features": []string{"password_login", "client_installations", "ordered_client_login", "available_models"},
		})
	})
	webSession := gin.H{"web_session_credential": "test-session", "web_session_expires_at": "2099-01-01T00:00:00Z", "web_session_host_frame_source": "https://*.hosts.example.test"}
	router.POST("/api/auth/client-login", func(c *gin.Context) {
		value := gin.H{"installation_id": "i1234567", "client_credential": "test-client", "client_expires_at": "2099-01-01T00:00:00Z", "sync_credential": "test-sync", "sync_expires_at": "2099-01-01T00:00:00Z"}
		for k, v := range webSession {
			value[k] = v
		}
		c.JSON(200, value)
	})
	router.POST("/api/auth/client-web-session", func(c *gin.Context) { c.JSON(200, webSession) })
	router.GET("/api/available-models", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"items": []gin.H{{"id": "p1234567", "name": "本机测试", "model_name": "synthetic-model",
				"capabilities": gin.H{"text": true, "vision": false, "tools": false}}},
			"configuration_status": "configured", "default_model_configured": true, "default_model_id": "p1234567",
		})
	})
	router.GET("/api/me", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"id": "u1234567", "name": "本地测试", "role": "user", "status": "approved", "must_change_password": false,
			"quota": gin.H{"hosts": 1, "cpu_milli": 4000, "mem_mib": 8192}, "usage": gin.H{"hosts": 0, "cpu_milli": 0, "mem_mib": 0}, "default_host_resources": gin.H{"cpu_milli": 1000, "mem_mib": 2048},
		})
	})
	router.GET("/api/me/preferences", func(c *gin.Context) { c.JSON(200, gin.H{}) })
	// The preserved Morde portal shell loads personal-data sync in the
	// background. This fixture has no personal data, so return a valid empty
	// page instead of making the desktop acceptance log a misleading 404.
	router.GET("/api/sync/snapshot", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"watermark": 0, "items": []any{}, "next_cursor": nil})
	})
	router.GET("/api/sync/changes", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"items": []any{}, "through_sequence": 0, "next_after_sequence": 0, "has_more": false})
	})
	router.GET("/api/notifications", func(c *gin.Context) { c.JSON(200, gin.H{"items": []any{}, "next_cursor": nil}) })
	router.GET("/api/notifications/incremental", func(c *gin.Context) { c.JSON(200, gin.H{"items": []any{}, "cursor": "fixture", "has_more": false}) })
	stop := make(chan struct{}, 1)
	router.POST("/__fixture/stop", func(c *gin.Context) {
		select {
		case stop <- struct{}{}:
		default:
		}
		c.Status(http.StatusNoContent)
	})
	registerOpenMausBotDesktopBusinessFixture(router)
	router.NoRoute(func(c *gin.Context) {
		c.JSON(404, gin.H{"error": gin.H{"code": "not_found", "message": "fixture route unavailable"}})
	})
	listener, err := net.Listen("tcp", "127.0.0.1:33911")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	t.Log("desktop fixture ready on 127.0.0.1:33911")
	server := &http.Server{Handler: router}
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	select {
	case <-stop:
		_ = server.Close()
		if err := <-result; err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Fatal(err)
		}
	case err := <-result:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Fatal(err)
		}
	}
}
