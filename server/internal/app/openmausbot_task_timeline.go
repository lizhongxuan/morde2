package app

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/record"
)

type OpenMausBotTaskTimeline struct {
	Items             []OpenMausBotTaskEvent
	Linked, Truncated bool
}

type OpenMausBotTaskEvent struct {
	Kind, Title, Detail, ToolName, Outcome string
	At                                     *time.Time
	InputSize, OutputSize                  *int
	Clipped                                bool
}

// TaskTimeline accepts only the opaque feed key. Re-resolve visibility and thread
// ownership on every read, including refreshes after logout or reassignment.
func (s *OpenMausBotService) TaskTimeline(ctx context.Context, principal identity.Principal, botID, taskID string) (OpenMausBotTaskTimeline, error) {
	var result OpenMausBotTaskTimeline
	if !domain.ValidBotProfileID(botID) || taskID == "" || len(taskID) > 512 {
		return result, domain.InvalidArgument("task_id", "invalid task selection")
	}
	feed, err := s.ListTaskFeed(ctx, principal, botID)
	if err != nil {
		return result, err
	}
	var item OpenMausBotTaskFeedItem
	for _, candidate := range feed.Items {
		if candidate.ID == taskID && candidate.BotID == botID {
			if item.ID != "" {
				return result, domain.NewError(domain.CodeConflict, "task selection is ambiguous")
			}
			item = candidate
		}
	}
	if item.ID == "" {
		return result, domain.NewError(domain.CodeNotFound, "task not available")
	}
	result.Linked = item.ThreadID != ""
	if item.startedAt != nil {
		title := "创建工作任务"
		if item.Source == OpenMausBotTaskFeedRoutineRun {
			title = "开始执行计划"
		}
		result.Items = append(result.Items, OpenMausBotTaskEvent{Kind: "start", Title: title, At: taskEventTime(*item.startedAt)})
	}
	if result.Linked {
		reader, ok := s.runtime.(OpenMausBotMessageRuntime)
		if !ok {
			return OpenMausBotTaskTimeline{}, domain.NewError(domain.CodeHostNotReady, "task messages unavailable")
		}
		events, partial, err := readTaskBranch(ctx, reader, principal.UserID, item)
		if err != nil {
			return OpenMausBotTaskTimeline{}, err
		}
		result.Truncated = partial
		result.Items = append(result.Items, events...)
	}
	if item.Status == "ended" {
		event := OpenMausBotTaskEvent{Kind: "finish", Title: "计划运行结束"}
		if item.Source == OpenMausBotTaskFeedHandoff {
			event.Title = "委派结束"
		}
		if item.finishedAt != nil {
			event.At = taskEventTime(*item.finishedAt)
		}
		switch item.StatusDetail {
		case "completed", "done":
			event.Outcome = "ok"
		case "cancelled":
			event.Outcome = "cancelled"
		case "failed":
			event.Outcome = "failed"
		case "missed":
			event.Title = "错过计划执行时间"
		}
		result.Items = append(result.Items, event)
	}
	return result, nil
}

func taskEventTime(ms int64) *time.Time {
	if !validOpenMausBotRoutineTimestamp(ms) {
		return nil
	}
	at := time.UnixMilli(ms).UTC()
	return &at
}

// OpenMausBot pages contain sibling branches and arrive newest page first.
// Follow only the captured leaf's parent chain. Never cross a room request
// boundary. A partial handoff with no verified start cannot expose any tools.
func readTaskBranch(ctx context.Context, reader OpenMausBotMessageRuntime, owner string, item OpenMausBotTaskFeedItem) ([]OpenMausBotTaskEvent, bool, error) {
	const limit = 200
	var events []OpenMausBotTaskEvent
	var before, wanted string
	seen := map[string]bool{}
	complete, matchedAssignment := false, false
	for pageNumber := 0; pageNumber < 10; pageNumber++ {
		page, err := reader.ListOpenMausBotMessages(ctx, owner, item.runtimeBotID, item.ThreadID, before, limit)
		if err != nil {
			return nil, false, openMausBotUnavailable(err)
		}
		if len(page.Items) == 0 {
			complete = pageNumber == 0 && !page.HasMore && page.ActiveLeafID == nil
			break
		}
		if pageNumber == 0 {
			if page.ActiveLeafID == nil {
				return nil, true, nil
			}
			wanted = *page.ActiveLeafID
		}
		for i := len(page.Items) - 1; i >= 0; i-- {
			var row taskTraceMessage
			if json.Unmarshal(page.Items[i].Payload, &row) != nil || !validOpenMausBotClientMessageID(row.ID) || seen[row.ID] {
				return nil, false, domain.NewError(domain.CodeConflict, "inconsistent task history")
			}
			seen[row.ID] = true
			before = row.ID
			if row.ID != wanted {
				continue
			}
			if row.RoomRequest != nil && row.RoomRequest.Phase == "request" {
				if item.assignmentID != "" && (row.RoomRequest.ID != item.assignmentID || row.Role != "bot") {
					return nil, true, nil
				}
				if item.assignmentID != "" {
					events = append(events, OpenMausBotTaskEvent{Kind: "handoff", Title: "收到委派", At: taskEventTime(row.At)})
					complete, matchedAssignment = true, true
					break
				}
			}
			if e := row.event(); e.Kind != "" {
				events = append(events, e)
			}
			wanted = row.ParentID
			if wanted == "" {
				complete = !page.HasMore || i > 0
				break
			}
		}
		if wanted == "" || complete || !page.HasMore {
			break
		}
	}
	if item.assignmentID != "" && !matchedAssignment {
		return nil, true, nil
	}
	slices.Reverse(events)
	return events, !complete, nil
}

// Deliberately exclude transcript text, CLI commands, tool output contents,
// provider reasoning, raw arguments and upstream paths from the public DTO.
type taskTraceMessage struct {
	ID, ParentID, Role, Kind                           string
	At                                                 int64
	TurnTerminal, RequestCancelled, Steered, Automated bool
	TurnSucceeded                                      *bool
	RoomRequest                                        *struct{ ID, Phase string }
	From, ThreadRef, Handoff, Comm, Relay              json.RawMessage
	Card                                               map[string]json.RawMessage
	Tool                                               *struct {
		Name          string
		OK            *bool
		Input, Output *string
		Clipped       bool
		Step          *taskToolStep
	}
}

func (row taskTraceMessage) event() OpenMausBotTaskEvent {
	e := OpenMausBotTaskEvent{At: taskEventTime(row.At)}
	if row.RoomRequest != nil || len(row.ThreadRef) > 0 || len(row.Handoff) > 0 {
		e.Kind, e.Title = "handoff", "更新协作进度"
		if row.RoomRequest != nil && row.RoomRequest.Phase == "result" {
			e.Title = "收到协作结果"
		}
		return e
	}
	if len(row.From) > 0 || len(row.Comm) > 0 || len(row.Relay) > 0 {
		e.Kind, e.Title = "activity", "收到协作消息"
		return e
	}
	if row.Role == "user" {
		e.Kind, e.Title = "request", "收到任务请求"
		if row.Automated {
			e.Title = "收到自动触发请求"
		}
		if row.Steered {
			e.Title = "收到补充指令"
		}
		if row.RequestCancelled {
			e.Outcome = "cancelled"
		}
		return e
	}
	if row.Role != "bot" {
		return e
	}
	switch row.Kind {
	case "text":
		e.Kind, e.Title = "reply", "Bot 回复"
		if row.TurnTerminal {
			e.Title = "本轮回复结束"
			e.Outcome = taskOutcome(row.TurnSucceeded)
		}
	case "options":
		e.Kind, e.Title = "activity", "请求确认"
		switch requestStringField(row.Card, "requestType") {
		case "question":
			e.Kind, e.Title = "question", "提出追问"
		case "permission":
			e.Kind, e.Title = "approval", "请求授权"
			if name := taskToolName(requestStringField(row.Card, "tool")); name != "" {
				e.Detail = "申请使用 " + name
			}
		}
		switch openMausBotRequestCardState(row.Card) {
		case OpenMausBotRequestSettled:
			answer := strings.ToLower(requestStringField(row.Card, "answered"))
			if e.Kind != "approval" && answer != "" {
				e.Title = "已答复请求"
				break
			}
			switch answer {
			case "allow", "allowed":
				e.Title = "已允许本次操作"
			case "deny", "denied":
				e.Title = "已拒绝本次操作"
			case "":
				e.Title = "请求已关闭"
			default:
				e.Title = "已答复请求"
			}
		case OpenMausBotRequestPending:
			e.Outcome = "pending"
		default:
			e.Outcome = "unknown"
		}
	case "activity":
		e.Kind, e.Title = "activity", "运行记录"
		if row.Tool == nil {
			return e
		}
		switch {
		case strings.HasPrefix(row.Tool.Name, "stopped:"):
			e.Title, e.Outcome = "本轮已停止", "cancelled"
			return e
		case strings.HasPrefix(row.Tool.Name, "error:"):
			e.Title, e.Outcome = "执行遇到错误", "failed"
			return e
		}
		name := taskToolName(row.Tool.Name)
		if name == "" {
			e.Title = "运行通知"
			return e
		}
		e.Kind, e.Title, e.ToolName = "tool", taskToolTitle(name), name
		e.Outcome = taskOutcome(row.Tool.OK)
		e.Detail = row.Tool.Step.description()
		if row.Tool.OK == nil {
			e.Detail = strings.TrimSpace(e.Detail + " 尚未收到工具结果。")
		}
		if row.Tool.Input != nil {
			n := len(*row.Tool.Input)
			e.InputSize = &n
		}
		if row.Tool.Output != nil {
			n := len(*row.Tool.Output)
			e.OutputSize = &n
		}
		e.Clipped = row.Tool.Clipped
	case "compaction":
		e.Kind, e.Title = "activity", "整理会话上下文"
	case "screen":
		e.Kind, e.Title = "activity", "记录电脑画面"
	case "connector":
		e.Kind, e.Title = "activity", "请求连接应用"
	case "signin", "secret":
		e.Kind, e.Title = "activity", "请求身份验证"
	case "routine.run":
		e.Kind, e.Title = "activity", "更新计划执行记录"
	}
	return e
}

func taskOutcome(ok *bool) string {
	if ok == nil {
		return "unknown"
	}
	if *ok {
		return "ok"
	}
	return "failed"
}

func taskToolTitle(name string) string {
	switch strings.ToLower(name) {
	case "bash", "shell", "shell_exec", "exec_command", "powershell":
		return "执行命令"
	case "read", "read_file", "file_read":
		return "读取文件"
	case "edit", "multiedit", "apply_patch":
		return "修改文件"
	case "write", "file_write", "write_file":
		return "写入文件"
	case "websearch", "web_search":
		return "搜索网页"
	case "webfetch", "web_fetch":
		return "读取网页"
	case "grep", "glob", "search_files":
		return "检索文件"
	case "ls", "file_list", "list_directory":
		return "查看目录"
	case "ask_user", "askuserquestion":
		return "询问用户"
	}
	return "调用工具"
}

// Only use the upstream's already-redacted LiveStep target, never its
// "detail" (may be a command), tool.summary, input, output or a spill file.
type taskToolStep struct{ Activity, Target string }

var taskStepTarget = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._()…-]{0,59}$`)

func (step *taskToolStep) description() string {
	if step == nil {
		return ""
	}
	target := strings.TrimSpace(step.Target)
	if step.Activity == "command" {
		// A program name is sufficient. Its arguments may be confidential.
		target, _, _ = strings.Cut(target, " ")
	}
	if !taskStepTarget.MatchString(target) || WorkspaceFileOperationPathIsSensitive(target) ||
		taskSecret(target) {
		return ""
	}
	switch step.Activity {
	case "read", "edit", "write":
		return "文件 · " + target
	case "command":
		return "程序 · " + target
	case "fetch":
		return "站点 · " + target
	case "web", "search":
		return "检索 · " + target
	}
	return ""
}

func taskSecret(value string) bool {
	lower := strings.ToLower(value)
	return record.ContainsSensitiveContent([]byte(value)) || strings.HasPrefix(lower, "sk-") ||
		strings.HasPrefix(lower, "ghp_") || strings.HasPrefix(lower, "eyj") ||
		strings.Contains(lower, "bearer ") || strings.Contains(lower, "private key")
}

var taskToolIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,199}$`)

func taskToolName(name string) string {
	if mapping, _, _, ok := parseOpenMausBotResourceToolName(name); ok {
		return mapping.name
	}
	// Activity rows also carry arbitrary sentences (notices, prompts, relays).
	if !taskToolIdentifier.MatchString(name) || strings.Contains(name, openMausBotResourceToolPrefix) ||
		taskSecret(name) {
		return ""
	}
	switch strings.ToLower(name) {
	case "error", "notice", "recovery", "stopped", "thinking", "status", "warning", "resumed", "cancelled":
		return ""
	}
	return name
}
