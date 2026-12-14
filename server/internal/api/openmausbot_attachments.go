package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type conversationWorkspaceReader interface {
	ReadConversationWorkspaceFiles(context.Context, identity.Principal, app.OpenMausBotWorkspaceFilesQuery) (app.OpenMausBotWorkspaceFilePage, error)
}

func readOpenMausBotWorkspaceFiles(service OpenMausBotConversationMessageService) gin.HandlerFunc {
	return openMausBotMessageHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		c.Header("Cache-Control", "private, no-store")
		reader, ok := service.(conversationWorkspaceReader)
		if !ok {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "workspace files unavailable"))
			return
		}
		var request struct {
			HostID      string                                 `json:"host_id"`
			WorkspaceID string                                 `json:"workspace_id"`
			Revision    *int64                                 `json:"revision"`
			After       string                                 `json:"after"`
			File        *app.OpenMausBotWorkspaceFileReference `json:"file"`
		}
		if !decodeStrictTaskJSON(c, &request) {
			return
		}
		page, err := reader.ReadConversationWorkspaceFiles(c.Request.Context(), principal, app.OpenMausBotWorkspaceFilesQuery{
			BotID: botID, ConversationID: conversationID, HostID: request.HostID, WorkspaceID: request.WorkspaceID, Revision: request.Revision, After: request.After, File: request.File,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.JSON(http.StatusOK, struct {
			Items     []app.OpenMausBotWorkspaceFileReference `json:"items"`
			Revision  int64                                   `json:"revision"`
			NextAfter string                                  `json:"next_after,omitempty"`
			Preview   *string                                 `json:"preview,omitempty"`
		}{Items: page.Items, Revision: page.Revision, NextAfter: page.NextAfter, Preview: page.Preview})
	})
}
