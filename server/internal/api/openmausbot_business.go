package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

const openMausBotListMaxCursorBytes = 2048

type OpenMausBotBusinessService interface {
	ListPage(context.Context, identity.Principal, app.PageRequest) (app.OpenMausBotPage, error)
	Create(context.Context, identity.Principal, app.CreateOpenMausBotCommand) (app.OpenMausBot, bool, error)
	Get(context.Context, identity.Principal, string) (app.OpenMausBot, error)
	Patch(context.Context, identity.Principal, app.PatchOpenMausBotCommand) (app.OpenMausBot, error)
	Delete(context.Context, identity.Principal, string, string) error
	CreateConversation(context.Context, identity.Principal, app.CreateOpenMausBotConversationCommand) (app.OpenMausBotConversation, bool, error)
	ListConversations(context.Context, identity.Principal, string) ([]app.OpenMausBotConversation, error)
	GetConversation(context.Context, identity.Principal, string, string) (app.OpenMausBotConversation, error)
	PatchConversation(context.Context, identity.Principal, app.PatchOpenMausBotConversationCommand) (app.OpenMausBotConversation, error)
	DeleteConversation(context.Context, identity.Principal, string, string, string) error
}

type openMausBotResponse struct {
	ID          string               `json:"id"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
	State       app.OpenMausBotState `json:"state"`
}

type openMausBotListResponse struct {
	Items      []openMausBotResponse `json:"items"`
	NextCursor *string               `json:"next_cursor"`
}

type openMausBotConversationResponse struct {
	ID        string                           `json:"id"`
	BotID     string                           `json:"bot_id"`
	Title     string                           `json:"title"`
	State     app.OpenMausBotConversationState `json:"state"`
	CreatedAt time.Time                        `json:"created_at"`
	UpdatedAt time.Time                        `json:"updated_at"`
}

type openMausBotConversationListResponse struct {
	Items []openMausBotConversationResponse `json:"items"`
}

func registerOpenMausBotRoutes(group *gin.RouterGroup, service OpenMausBotBusinessService, proxy *openMausBotProxy) {
	group.GET("/bots", listOpenMausBots(service))
	group.POST("/bots", createOpenMausBot(service))
	group.GET("/bots/:id", getOpenMausBot(service))
	group.PATCH("/bots/:id", patchOpenMausBot(service))
	group.DELETE("/bots/:id", deleteOpenMausBot(service))
	group.GET("/bots/:id/conversations", listOpenMausBotConversations(service))
	group.POST("/bots/:id/conversations", createOpenMausBotConversation(service))
	group.GET("/bots/:id/conversations/:conversation_id", getOpenMausBotConversation(service))
	group.PATCH("/bots/:id/conversations/:conversation_id", patchOpenMausBotConversation(service))
	group.DELETE("/bots/:id/conversations/:conversation_id", deleteOpenMausBotConversation(service))
	messaging, _ := service.(OpenMausBotConversationMessageService)
	registerOpenMausBotMessageRoutes(group, service, messaging, proxy)
	requests, _ := service.(OpenMausBotConversationRequestService)
	registerOpenMausBotRequestRoutes(group, requests)
	tasks, _ := service.(OpenMausBotConversationTaskService)
	registerOpenMausBotTaskRoutes(group, tasks)
	taskFeed, _ := service.(OpenMausBotTaskFeedService)
	registerOpenMausBotTaskFeedRoutes(group, taskFeed)
	pendingRequests, _ := service.(OpenMausBotPendingRequestService)
	registerOpenMausBotPendingRequestRoutes(group, pendingRequests)
	routines, _ := service.(OpenMausBotRoutineService)
	registerOpenMausBotRoutineRoutes(group, routines)
	settings, _ := service.(OpenMausBotSettingsSummaryService)
	registerOpenMausBotSettingsRoutes(group, settings)
	registerOpenMausBotConversationActions(group, service)
}

func listOpenMausBots(service OpenMausBotBusinessService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		request, ok := parseOpenMausBotListQuery(c)
		if !ok {
			return
		}
		page, err := service.ListPage(c.Request.Context(), principal, request)
		if err != nil {
			writeError(c, err)
			return
		}
		response := openMausBotListResponse{Items: make([]openMausBotResponse, 0, len(page.Items)), NextCursor: cursorPointer(page.NextCursor)}
		for _, value := range page.Items {
			response.Items = append(response.Items, toOpenMausBotResponse(value))
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	}
}

func parseOpenMausBotListQuery(c *gin.Context) (app.PageRequest, bool) {
	query := c.Request.URL.Query()
	for name, values := range query {
		if (name != "limit" && name != "cursor") || len(values) != 1 {
			writeError(c, domain.InvalidArgument("query", "Bot list query is invalid"))
			return app.PageRequest{}, false
		}
	}
	request := app.PageRequest{Limit: app.OpenMausBotDefaultPageSize}
	if values, found := query["limit"]; found {
		if values[0] == "" || len(values[0]) > 3 {
			writeError(c, domain.InvalidArgument("limit", "Bot page size is out of range"))
			return app.PageRequest{}, false
		}
		limit, err := strconv.ParseInt(values[0], 10, 32)
		if err != nil || limit < 1 || limit > int64(app.OpenMausBotMaxPageSize) {
			writeError(c, domain.InvalidArgument("limit", "Bot page size is out of range"))
			return app.PageRequest{}, false
		}
		request.Limit = int32(limit)
	}
	if values, found := query["cursor"]; found {
		if values[0] == "" || len(values[0]) > openMausBotListMaxCursorBytes {
			writeError(c, domain.InvalidArgument("cursor", "Bot page cursor is invalid"))
			return app.PageRequest{}, false
		}
		request.Cursor = values[0]
	}
	return request, true
}

func createOpenMausBot(service OpenMausBotBusinessService) gin.HandlerFunc {
	type request struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		value, replayed, err := service.Create(c.Request.Context(), principal, app.CreateOpenMausBotCommand{
			Name: body.Name, Description: body.Description, IdempotencyKey: c.GetHeader("Idempotency-Key"),
		})
		if err != nil {
			writeError(c, err)
			return
		}
		status := http.StatusCreated
		if replayed {
			status = http.StatusOK
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(status, toOpenMausBotResponse(value))
	}
}

func getOpenMausBot(service OpenMausBotBusinessService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		id, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		value, err := service.Get(c.Request.Context(), principal, id)
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, toOpenMausBotResponse(value))
	}
}

func patchOpenMausBot(service OpenMausBotBusinessService) gin.HandlerFunc {
	type request struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		id, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		value, err := service.Patch(c.Request.Context(), principal, app.PatchOpenMausBotCommand{
			ID: id, Name: body.Name, Description: body.Description,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, toOpenMausBotResponse(value))
	}
}

func deleteOpenMausBot(service OpenMausBotBusinessService) gin.HandlerFunc {
	type request struct {
		ConfirmBotID string `json:"confirm_bot_id"`
	}
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		id, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		if err := service.Delete(c.Request.Context(), principal, id, body.ConfirmBotID); err != nil {
			writeError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func toOpenMausBotResponse(value app.OpenMausBot) openMausBotResponse {
	return openMausBotResponse{ID: value.ID, Name: value.Name, Description: value.Description, State: value.State}
}

func listOpenMausBotConversations(service OpenMausBotBusinessService) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		values, err := service.ListConversations(c.Request.Context(), principal, botID)
		if err != nil {
			writeError(c, err)
			return
		}
		response := openMausBotConversationListResponse{Items: make([]openMausBotConversationResponse, 0, len(values))}
		for _, value := range values {
			response.Items = append(response.Items, toOpenMausBotConversationResponse(value))
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, response)
	}
}

func createOpenMausBotConversation(service OpenMausBotBusinessService) gin.HandlerFunc {
	type request struct {
		Title string `json:"title"`
	}
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		value, replayed, err := service.CreateConversation(c.Request.Context(), principal, app.CreateOpenMausBotConversationCommand{
			BotID: botID, Title: body.Title, IdempotencyKey: c.GetHeader("Idempotency-Key"),
		})
		if err != nil {
			writeError(c, err)
			return
		}
		status := http.StatusCreated
		if replayed {
			status = http.StatusOK
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(status, toOpenMausBotConversationResponse(value))
	}
}

func getOpenMausBotConversation(service OpenMausBotBusinessService) gin.HandlerFunc {
	return openMausBotConversationHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		value, err := service.GetConversation(c.Request.Context(), principal, botID, conversationID)
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, toOpenMausBotConversationResponse(value))
	})
}

func patchOpenMausBotConversation(service OpenMausBotBusinessService) gin.HandlerFunc {
	type request struct {
		Title string `json:"title"`
	}
	return openMausBotConversationHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		value, err := service.PatchConversation(c.Request.Context(), principal, app.PatchOpenMausBotConversationCommand{
			BotID: botID, ConversationID: conversationID, Title: body.Title,
		})
		if err != nil {
			writeError(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, toOpenMausBotConversationResponse(value))
	})
}

func deleteOpenMausBotConversation(service OpenMausBotBusinessService) gin.HandlerFunc {
	type request struct {
		ConfirmConversationID string `json:"confirm_conversation_id"`
	}
	return openMausBotConversationHandler(service, func(c *gin.Context, principal identity.Principal, botID, conversationID string) {
		var body request
		if !decodeStrictTaskJSON(c, &body) {
			return
		}
		if err := service.DeleteConversation(c.Request.Context(), principal, botID, conversationID, body.ConfirmConversationID); err != nil {
			writeError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

func openMausBotConversationHandler(service OpenMausBotBusinessService,
	handle func(*gin.Context, identity.Principal, string, string)) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := principalFrom(c)
		if !ok {
			unauthenticated(c)
			return
		}
		if service == nil {
			writeError(c, domain.NewError(domain.CodeHostNotReady, "OpenMausBot runtime is unavailable"))
			return
		}
		botID, ok := safeID(c, "id", domain.ValidBotProfileID)
		if !ok {
			return
		}
		conversationID, ok := safeIDParam(c, "conversation_id", "conversation_id", domain.ValidConversationID)
		if !ok {
			return
		}
		handle(c, principal, botID, conversationID)
	}
}

func toOpenMausBotConversationResponse(value app.OpenMausBotConversation) openMausBotConversationResponse {
	return openMausBotConversationResponse{ID: value.ID, BotID: value.BotID, Title: value.Title, State: value.State,
		CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}
}
