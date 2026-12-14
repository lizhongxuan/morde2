package api

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const openMausBotResourceCapabilityHeaderName = "X-Morde-Resource-Capability"

const openMausBotResourceToolExecutionResponseMaxBytes = 60 * 1024

// OpenMausBotResourceToolCatalogService derives a per-send tool catalog from
// the opaque capability. The capability is never returned to the runtime.
type OpenMausBotResourceToolCatalogService interface {
	ListToolsForCapability(context.Context, string) ([]app.OpenMausBotResourceToolDefinition, error)
}

type OpenMausBotResourceToolExecutionService interface {
	Execute(context.Context, string, string, string, json.RawMessage) (string, error)
}

type openMausBotResourceToolCatalogResponse struct {
	Tools []openMausBotResourceTool `json:"tools"`
}

type openMausBotResourceTool struct {
	Type     string                            `json:"type"`
	Function openMausBotResourceToolDefinition `json:"function"`
}

type openMausBotResourceToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

func (h *api) openMausBotResourceTools(c *gin.Context) {
	forwarded := c.GetHeader("Forwarded") != "" || c.GetHeader("X-Forwarded-For") != "" ||
		c.GetHeader("X-Forwarded-Host") != "" || c.GetHeader("X-Forwarded-Proto") != "" || c.GetHeader("X-Real-IP") != ""
	capabilities := c.Request.Header.Values(openMausBotResourceCapabilityHeaderName)
	if h.deps.OpenMausBotResourceTools == nil || !localOpenMausBotModelRequest(c.Request.RemoteAddr, forwarded) ||
		c.Request.Method != http.MethodGet || c.Request.URL.RawQuery != "" || c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) != 0 ||
		len(capabilities) != 1 || strings.TrimSpace(capabilities[0]) == "" ||
		len(c.Request.Header.Values("Authorization")) != 0 || len(c.Request.Header.Values("Cookie")) != 0 ||
		c.GetHeader("Origin") != "" || c.GetHeader("Referer") != "" {
		writeModelGatewayError(c, domain.NewError(domain.CodeUnauthenticated, "OpenMausBot resource tools are unavailable"))
		return
	}
	definitions, err := h.deps.OpenMausBotResourceTools.ListToolsForCapability(c.Request.Context(), capabilities[0])
	if err != nil {
		writeModelGatewayError(c, err)
		return
	}
	response := openMausBotResourceToolCatalogResponse{Tools: make([]openMausBotResourceTool, 0, len(definitions))}
	for _, definition := range definitions {
		if definition.Name == "" || definition.Description == "" || len(definition.Parameters) == 0 || !json.Valid(definition.Parameters) {
			writeModelGatewayError(c, domain.NewError(domain.CodeInternal, "OpenMausBot resource tool catalog is invalid"))
			return
		}
		response.Tools = append(response.Tools, openMausBotResourceTool{
			Type: "function",
			Function: openMausBotResourceToolDefinition{
				Name: definition.Name, Description: definition.Description, Parameters: append(json.RawMessage(nil), definition.Parameters...),
			},
		})
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, response)
}

type openMausBotResourceToolExecutionRequest struct {
	ToolCallID string          `json:"tool_call_id"`
	Name       string          `json:"name"`
	Arguments  json.RawMessage `json:"arguments"`
}

func (h *api) openMausBotResourceToolExecute(c *gin.Context) {
	forwarded := c.GetHeader("Forwarded") != "" || c.GetHeader("X-Forwarded-For") != "" ||
		c.GetHeader("X-Forwarded-Host") != "" || c.GetHeader("X-Forwarded-Proto") != "" || c.GetHeader("X-Real-IP") != ""
	capabilities := c.Request.Header.Values(openMausBotResourceCapabilityHeaderName)
	mediaType, _, mediaTypeErr := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if h.deps.OpenMausBotResourceExecutor == nil || !localOpenMausBotModelRequest(c.Request.RemoteAddr, forwarded) ||
		c.Request.Method != http.MethodPost || c.Request.URL.RawQuery != "" || c.Request.ContentLength <= 0 ||
		c.Request.ContentLength > 20*1024 || len(c.Request.TransferEncoding) != 0 || len(capabilities) != 1 ||
		strings.TrimSpace(capabilities[0]) == "" || len(c.Request.Header.Values("Authorization")) != 0 ||
		len(c.Request.Header.Values("Cookie")) != 0 || c.GetHeader("Proxy-Authorization") != "" ||
		c.GetHeader("Origin") != "" || c.GetHeader("Referer") != "" || c.GetHeader("Content-Encoding") != "" ||
		mediaTypeErr != nil || mediaType != "application/json" {
		writeOpenMausBotResourceToolError(c, http.StatusUnauthorized)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 20*1024)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var request openMausBotResourceToolExecutionRequest
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		strings.TrimSpace(request.ToolCallID) == "" || strings.TrimSpace(request.Name) == "" ||
		len(request.Arguments) == 0 || !json.Valid(request.Arguments) {
		writeOpenMausBotResourceToolError(c, http.StatusBadRequest)
		return
	}
	content, err := h.deps.OpenMausBotResourceExecutor.Execute(c.Request.Context(), capabilities[0],
		request.ToolCallID, request.Name, request.Arguments)
	if err != nil {
		writeOpenMausBotResourceToolError(c, http.StatusBadGateway)
		return
	}
	response, err := json.Marshal(struct {
		OK      bool   `json:"ok"`
		Content string `json:"content"`
	}{OK: true, Content: content})
	if err != nil || len(response) > openMausBotResourceToolExecutionResponseMaxBytes {
		writeOpenMausBotResourceToolError(c, http.StatusBadGateway)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/json; charset=utf-8", response)
}

func writeOpenMausBotResourceToolError(c *gin.Context, status int) {
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"error": "resource tool failed"})
}
