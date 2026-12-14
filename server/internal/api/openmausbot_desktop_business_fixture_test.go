package api

import (
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// registerOpenMausBotDesktopBusinessFixture serves synthetic in-memory data to
// the opt-in real morde-pc fixture. It never starts a model or reads user data.
func registerOpenMausBotDesktopBusinessFixture(router *gin.Engine) {
	type fixture struct {
		mu               sync.Mutex
		bots             map[string]map[string]any
		conversations    map[string]map[string]map[string]any
		messages         map[string][]map[string]any
		deliveries       map[string][]map[string]any
		activeLeaves     map[string]string
		stoppedMessages  map[string]bool
		requests         map[string]map[string]any
		requestCards     map[string]map[string]any
		nextBot          int
		nextConversation int
		nextMessage      int
	}
	state := &fixture{
		bots: make(map[string]map[string]any), conversations: make(map[string]map[string]map[string]any),
		messages: make(map[string][]map[string]any), deliveries: make(map[string][]map[string]any),
		activeLeaves: make(map[string]string), requests: make(map[string]map[string]any), requestCards: make(map[string]map[string]any),
		stoppedMessages: make(map[string]bool),
		nextBot:         3, nextConversation: 3, nextMessage: 1,
	}
	for _, bot := range []map[string]any{
		{"id": "bot_11111111111111111111111111111111", "name": "合成 Bot Alpha", "description": "仅用于本机 PC 验收", "state": "active"},
		{"id": "bot_22222222222222222222222222222222", "name": "合成 Bot Beta", "description": "仅用于本机 PC 验收", "state": "active"},
	} {
		id := bot["id"].(string)
		state.bots[id] = bot
		state.conversations[id] = make(map[string]map[string]any)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for index, botID := range []string{"bot_11111111111111111111111111111111", "bot_22222222222222222222222222222222"} {
		conversationID := fmt.Sprintf("c%07d", index+1)
		title := []string{"Alpha 验证会话", "Beta 验证会话"}[index]
		state.conversations[botID][conversationID] = map[string]any{
			"id": conversationID, "bot_id": botID, "title": title, "state": "active", "created_at": now, "updated_at": now,
		}
	}
	key := func(botID, conversationID string) string { return botID + "/" + conversationID }
	newMessage := func(role, kind, text string, extra map[string]any) map[string]any {
		state.nextMessage++
		message := map[string]any{"id": fmt.Sprintf("m%07d", state.nextMessage), "role": role, "kind": kind, "text": text, "at": time.Now().UTC().Format(time.RFC3339Nano)}
		for name, value := range extra {
			message[name] = value
		}
		return message
	}
	requestKey := func(botID, conversationID, requestID string) string {
		return key(botID, conversationID) + "/" + requestID
	}
	seedRequest := func(botID, conversationID, requestID, messageID, kind, title, summary, tool string, options []string) {
		card := map[string]any{
			"title": title, "subtitle": summary, "requestId": requestID, "requestType": kind,
			"options": options, "tool": tool, "answered": "", "answeredText": "",
			"dismissed": false, "expired": false, "stopped": false,
		}
		message := map[string]any{
			"id": messageID, "role": "bot", "kind": "options", "text": summary,
			"at": time.Now().UTC().Format(time.RFC3339Nano), "card": card,
		}
		messageKey := key(botID, conversationID)
		state.messages[messageKey] = append(state.messages[messageKey], message)
		state.requestCards[requestKey(botID, conversationID, requestID)] = card
		state.requests[requestKey(botID, conversationID, requestID)] = map[string]any{
			"bot_id": botID, "conversation_id": conversationID, "request_id": requestID, "message_id": messageID,
			"kind": kind, "state": "pending", "title": title, "summary": summary,
			"options": options, "tool": tool, "answered": "", "answered_text": "", "read_only_reason": "",
		}
	}
	seedRequest("bot_11111111111111111111111111111111", "c0000001", "fixture-permission-001", "fixture_message_perm_001",
		"permission", "本机合成审批", "需要批准一个合成文件读取操作。", "fs.read", []string{"Allow", "Deny"})
	seedRequest("bot_22222222222222222222222222222222", "c0000002", "fixture-question-001", "fixture_message_question_001",
		"question", "本机合成追问", "请为合成任务补充一条说明。", "", []string{})
	group := router.Group("/api")
	group.GET("/bots", func(c *gin.Context) {
		state.mu.Lock()
		defer state.mu.Unlock()
		items := make([]map[string]any, 0, len(state.bots))
		ids := make([]string, 0, len(state.bots))
		for id := range state.bots {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			items = append(items, state.bots[id])
		}
		c.JSON(http.StatusOK, gin.H{"items": items, "next_cursor": nil})
	})
	group.GET("/bot-tasks", func(c *gin.Context) {
		botID := c.Query("bot_id")
		state.mu.Lock()
		defer state.mu.Unlock()
		if botID != "" {
			if _, exists := state.bots[botID]; !exists {
				c.JSON(http.StatusOK, gin.H{"items": []any{}, "next_cursor": nil, "has_more": false,
					"as_of": time.Now().UTC(), "history_window_days": 90, "truncated": false})
				return
			}
		}
		now := time.Now().UTC()
		items := make([]map[string]any, 0, 4)
		for _, task := range []map[string]any{
			{"id": "fixture-running-alpha", "source": "wire_task", "bot_id": "bot_11111111111111111111111111111111",
				"bot_name": "合成 Bot Alpha", "title": "本机合成运行任务", "status": "running", "status_detail": "waiting",
				"updated_at": now, "conversation_id": "c0000001", "waiting_on": map[string]any{"kind": "person"},
				"why": "仅供本机任务列表验收"},
			{"id": "fixture-running-beta", "source": "handoff", "bot_id": "bot_22222222222222222222222222222222",
				"bot_name": "合成 Bot Beta", "title": "本机合成协作任务", "status": "running", "status_detail": "working",
				"updated_at": now.Add(-time.Minute), "conversation_id": "c0000002", "why": "仅供本机任务列表验收"},
			{"id": "fixture-ended-alpha", "source": "wire_task", "bot_id": "bot_11111111111111111111111111111111",
				"bot_name": "合成 Bot Alpha", "title": "本机合成已结束任务", "status": "ended", "status_detail": "failed",
				"updated_at": now.Add(-2 * time.Minute), "conversation_id": "c0000001", "why": "合成失败用于界面显示验收"},
			{"id": "fixture-unknown-beta", "source": "routine_run", "bot_id": "bot_22222222222222222222222222222222",
				"bot_name": "合成 Bot Beta", "title": "本机合成未核验记录", "status": "unknown", "status_detail": "archived",
				"updated_at": now.Add(-3 * time.Minute), "routine_id": "routine-fixture-02", "why": "结果未核验"},
		} {
			if botID == "" || task["bot_id"] == botID {
				items = append(items, task)
			}
		}
		c.JSON(http.StatusOK, gin.H{"items": items, "next_cursor": nil, "has_more": false,
			"as_of": now, "history_window_days": 90, "truncated": false})
	})
	group.GET("/bots/:id/routines", func(c *gin.Context) {
		botID := c.Param("id")
		state.mu.Lock()
		_, exists := state.bots[botID]
		state.mu.Unlock()
		if !exists {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "Bot not found"}})
			return
		}
		now := time.Now().UTC()
		items := []map[string]any{}
		if botID == "bot_11111111111111111111111111111111" {
			items = append(items, map[string]any{
				"id": "routine-fixture-01", "name": "每日合成检查", "enabled": true, "schedule_type": "daily",
				"next_run_at": now.Add(24 * time.Hour), "updated_at": now,
				"last_runs": []map[string]any{{"id": "run-fixture-01", "status": "completed", "scheduled_at": now.Add(-time.Hour),
					"started_at": now.Add(-time.Hour + time.Second), "finished_at": now.Add(-59 * time.Minute)}},
			})
		}
		c.JSON(http.StatusOK, gin.H{"bot_id": botID, "items": items, "truncated": false, "as_of": now})
	})
	group.GET("/bots/:id/settings-summary", func(c *gin.Context) {
		botID := c.Param("id")
		state.mu.Lock()
		bot, exists := state.bots[botID]
		state.mu.Unlock()
		if !exists {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "Bot not found"}})
			return
		}
		skills := []map[string]any{}
		if botID == "bot_11111111111111111111111111111111" {
			skills = append(skills, map[string]any{"name": "synthetic-summary-skill", "enabled": true})
		}
		c.JSON(http.StatusOK, gin.H{
			"bot_id": botID, "display_name": bot["name"], "model_id": "synthetic-model",
			"skills": skills, "skills_complete": true, "memory_index_bytes": 2048,
			"tools": []any{}, "tools_available": false, "tools_blocked_by": []string{"T09", "T10"},
		})
	})
	group.POST("/bots", func(c *gin.Context) {
		var input struct{ Name, Description string }
		if c.ShouldBindJSON(&input) != nil || input.Name == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "invalid synthetic Bot"}})
			return
		}
		state.mu.Lock()
		defer state.mu.Unlock()
		id := fmt.Sprintf("bot_%032x", state.nextBot)
		state.nextBot++
		bot := map[string]any{"id": id, "name": input.Name, "description": input.Description, "state": "active"}
		state.bots[id] = bot
		state.conversations[id] = make(map[string]map[string]any)
		c.JSON(http.StatusCreated, bot)
	})
	group.PATCH("/bots/:id", func(c *gin.Context) {
		state.mu.Lock()
		defer state.mu.Unlock()
		bot, ok := state.bots[c.Param("id")]
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "Bot not found"}})
			return
		}
		var input map[string]string
		if c.ShouldBindJSON(&input) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "invalid Bot"}})
			return
		}
		for name, value := range input {
			if name == "name" || name == "description" {
				bot[name] = value
			}
		}
		c.JSON(http.StatusOK, bot)
	})
	group.GET("/bots/:id/conversations", func(c *gin.Context) {
		state.mu.Lock()
		defer state.mu.Unlock()
		itemsByID, ok := state.conversations[c.Param("id")]
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "Bot not found"}})
			return
		}
		items := make([]map[string]any, 0, len(itemsByID))
		for _, conversation := range itemsByID {
			items = append(items, conversation)
		}
		c.JSON(http.StatusOK, gin.H{"items": items})
	})
	group.POST("/bots/:id/conversations", func(c *gin.Context) {
		var input struct {
			Title string `json:"title"`
		}
		if c.ShouldBindJSON(&input) != nil || input.Title == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "invalid conversation"}})
			return
		}
		state.mu.Lock()
		defer state.mu.Unlock()
		botID := c.Param("id")
		if _, ok := state.bots[botID]; !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "Bot not found"}})
			return
		}
		conversationID := fmt.Sprintf("c%07d", state.nextConversation)
		state.nextConversation++
		now := time.Now().UTC().Format(time.RFC3339Nano)
		conversation := map[string]any{"id": conversationID, "bot_id": botID, "title": input.Title, "state": "active", "created_at": now, "updated_at": now}
		state.conversations[botID][conversationID] = conversation
		c.JSON(http.StatusCreated, conversation)
	})
	group.PATCH("/bots/:id/conversations/:conversation_id", func(c *gin.Context) {
		state.mu.Lock()
		defer state.mu.Unlock()
		conversation, ok := state.conversations[c.Param("id")][c.Param("conversation_id")]
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "conversation not found"}})
			return
		}
		var input struct {
			Title string `json:"title"`
		}
		if c.ShouldBindJSON(&input) != nil || input.Title == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "invalid conversation"}})
			return
		}
		conversation["title"], conversation["updated_at"] = input.Title, time.Now().UTC().Format(time.RFC3339Nano)
		c.JSON(http.StatusOK, conversation)
	})
	group.GET("/bots/:id/conversations/:conversation_id/messages", func(c *gin.Context) {
		state.mu.Lock()
		defer state.mu.Unlock()
		conversation := state.conversations[c.Param("id")][c.Param("conversation_id")]
		if conversation == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "conversation not found"}})
			return
		}
		messageKey := key(c.Param("id"), c.Param("conversation_id"))
		messages := state.messages[messageKey]
		if messages == nil {
			messages = []map[string]any{}
		}
		deliveries := state.deliveries[messageKey]
		if deliveries == nil {
			deliveries = []map[string]any{}
		}
		items := append([]map[string]any(nil), messages...)
		leafID := state.activeLeaves[messageKey]
		var leaf any
		if leafID != "" {
			leaf = leafID
		}
		c.JSON(http.StatusOK, gin.H{"items": items, "deliveries": deliveries, "has_more": false, "active_leaf_id": leaf})
	})
	group.GET("/bots/:id/conversations/:conversation_id/requests/:request_id", func(c *gin.Context) {
		state.mu.Lock()
		defer state.mu.Unlock()
		request := state.requests[requestKey(c.Param("id"), c.Param("conversation_id"), c.Param("request_id"))]
		if request == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "synthetic request not found"}})
			return
		}
		c.JSON(http.StatusOK, request)
	})
	group.POST("/bots/:id/conversations/:conversation_id/requests/:request_id/responses", func(c *gin.Context) {
		var input struct {
			Behavior string `json:"behavior"`
			Message  string `json:"message"`
		}
		if c.ShouldBindJSON(&input) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "invalid synthetic request response"}})
			return
		}
		state.mu.Lock()
		defer state.mu.Unlock()
		requestID := c.Param("request_id")
		key := requestKey(c.Param("id"), c.Param("conversation_id"), requestID)
		request, card := state.requests[key], state.requestCards[key]
		if request == nil || card == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "synthetic request not found"}})
			return
		}
		if request["state"] != "pending" {
			c.JSON(http.StatusAccepted, gin.H{"request_id": requestID, "state": "already_settled"})
			return
		}
		kind := request["kind"]
		if (kind == "permission" && input.Behavior != "allow" && input.Behavior != "deny") ||
			(kind == "question" && (input.Behavior != "answer" || input.Message == "")) ||
			(kind != "permission" && kind != "question") {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "unsupported synthetic response"}})
			return
		}
		answered := input.Behavior
		switch input.Behavior {
		case "allow":
			answered = "Allow"
		case "deny":
			answered = "Deny"
		}
		request["state"], request["answered"], request["answered_text"] = "settled", answered, input.Message
		card["answered"], card["answeredText"] = answered, input.Message
		c.JSON(http.StatusAccepted, gin.H{"request_id": requestID, "state": "submitted"})
	})
	group.POST("/bots/:id/conversations/:conversation_id/messages", func(c *gin.Context) {
		var input struct {
			ClientMessageID string `json:"client_message_id"`
			Text            string `json:"text"`
		}
		if c.ShouldBindJSON(&input) != nil || input.ClientMessageID == "" || input.Text == "" || c.GetHeader("Idempotency-Key") == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "invalid synthetic message"}})
			return
		}
		state.mu.Lock()
		defer state.mu.Unlock()
		botID, conversationID := c.Param("id"), c.Param("conversation_id")
		if state.conversations[botID][conversationID] == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "conversation not found"}})
			return
		}
		messageKey := key(botID, conversationID)
		for _, message := range state.messages[messageKey] {
			if message["client_message_id"] == input.ClientMessageID {
				c.JSON(http.StatusOK, gin.H{"client_message_id": input.ClientMessageID, "state": "accepted", "queued": false})
				return
			}
		}
		userMessage := newMessage("user", "text", input.Text, map[string]any{"client_message_id": input.ClientMessageID, "delivery_state": "accepted"})
		if input.Text == "T07 合成活动任务" {
			state.activeLeaves[messageKey] = userMessage["id"].(string)
			state.messages[messageKey] = append(state.messages[messageKey], userMessage)
		} else {
			reply := newMessage("assistant", "text", "本机合成回执：已收到「"+input.Text+"」。", nil)
			state.messages[messageKey] = append(state.messages[messageKey], userMessage, reply)
			state.activeLeaves[messageKey] = ""
		}
		state.deliveries[messageKey] = append(state.deliveries[messageKey], map[string]any{"client_message_id": input.ClientMessageID, "state": "accepted", "queued": false, "updated_at": time.Now().UTC().Format(time.RFC3339Nano)})
		c.JSON(http.StatusAccepted, gin.H{"client_message_id": input.ClientMessageID, "state": "accepted", "queued": false})
	})
	group.POST("/bots/:id/conversations/:conversation_id/stop", func(c *gin.Context) {
		var input struct {
			ClientMessageID string `json:"client_message_id"`
		}
		if c.ShouldBindJSON(&input) != nil || input.ClientMessageID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "invalid synthetic stop"}})
			return
		}
		state.mu.Lock()
		defer state.mu.Unlock()
		messageKey := key(c.Param("id"), c.Param("conversation_id"))
		active := false
		for _, message := range state.messages[messageKey] {
			if message["client_message_id"] == input.ClientMessageID && message["id"] == state.activeLeaves[messageKey] {
				active = true
				break
			}
		}
		if !active {
			c.JSON(http.StatusConflict, gin.H{"error": gin.H{"message": "synthetic task is not active"}})
			return
		}
		stoppedKey := messageKey + "/" + input.ClientMessageID
		if state.stoppedMessages[stoppedKey] {
			c.JSON(http.StatusAccepted, gin.H{"client_message_id": input.ClientMessageID, "state": "already_stopped"})
			return
		}
		state.stoppedMessages[stoppedKey] = true
		c.JSON(http.StatusAccepted, gin.H{"client_message_id": input.ClientMessageID, "state": "stop_requested"})
	})
	group.GET("/bots/:id/conversations/:conversation_id/events", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)
		_, _ = fmt.Fprint(c.Writer, "id: fixture:1\nevent: ready\ndata: {\"cursor\":\"fixture:1\",\"resync\":true}\n\n")
		c.Writer.Flush()
		<-c.Request.Context().Done()
	})
}
