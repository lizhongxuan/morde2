package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

const (
	openMausBotTaskParentMessageLimit = 200
	openMausBotTaskEvidenceLimit      = 50
	openMausBotTaskReportMaxRunes     = 20_000
	openMausBotTaskFeedHistoryWindow  = 7 * 24 * time.Hour
	openMausBotTaskFeedTextLimit      = 512
	openMausBotTaskFeedWaiterLimit    = 80
)

type OpenMausBotDelegatedTaskState string

const (
	OpenMausBotDelegationClaimed OpenMausBotDelegatedTaskState = "claimed"
	OpenMausBotDelegationWorking OpenMausBotDelegatedTaskState = "working"
	OpenMausBotDelegationWaiting OpenMausBotDelegatedTaskState = "waiting"
	OpenMausBotDelegationDone    OpenMausBotDelegatedTaskState = "done"
	OpenMausBotDelegationFailed  OpenMausBotDelegatedTaskState = "failed"
	OpenMausBotDelegationUnknown OpenMausBotDelegatedTaskState = "unknown"
)

type OpenMausBotTaskWaitingOn struct {
	Kind string
	Name string
}

// OpenMausBotTaskEvidence contains metadata from an actual upstream tool
// activity receipt. Tool input and output are deliberately excluded.
type OpenMausBotTaskEvidence struct {
	MessageID string
	ToolName  string
	OK        bool
	TurnID    string
}

type OpenMausBotDelegatedTask struct {
	DelegationID       string
	ParentMessageID    string
	CollaboratorBotID  string
	CollaboratorName   string
	Title              string
	State              OpenMausBotDelegatedTaskState
	StateAt            time.Time
	WaitingOn          *OpenMausBotTaskWaitingOn
	Why                string
	DetailsAvailable   bool
	StatusConsistent   bool
	ResultReport       string
	ResultVerified     bool
	Evidence           []OpenMausBotTaskEvidence
	EvidenceTruncated  bool
	CanStop            bool
	StopGuard          string
	target             OpenMausBotDelegationTarget
	StopUnavailableWhy string
}

type OpenMausBotDelegatedTaskPage struct {
	MainBotID      string
	ConversationID string
	Items          []OpenMausBotDelegatedTask
	Truncated      bool
	AsOf           time.Time
}

type OpenMausBotRuntimeTaskHandoff struct {
	ID        string
	State     string
	WaitingOn *OpenMausBotTaskWaitingOn
	Why       string
	At        int64
}

type OpenMausBotRuntimeTask struct {
	ThreadID         string
	Title            string
	Busy             bool
	Activity         string
	CreatedAt        *int64
	UpdatedAt        *int64
	ArchivedAt       *int64
	ClosedBy         bool
	Outside          bool
	BotAPI           bool
	RoutineRunID     string
	OpenedByBotID    string
	OpenedByThreadID string
	OpenedByKind     string
	OpenedByOneShot  bool
	Handoff          *OpenMausBotRuntimeTaskHandoff
}

type OpenMausBotRuntimeTaskSnapshot struct {
	BotID     string
	Tasks     []OpenMausBotRuntimeTask
	Truncated bool
}

type OpenMausBotTaskFeedSource string

const (
	OpenMausBotTaskFeedHandoff    OpenMausBotTaskFeedSource = "handoff"
	OpenMausBotTaskFeedWireTask   OpenMausBotTaskFeedSource = "wire_task"
	OpenMausBotTaskFeedRoutineRun OpenMausBotTaskFeedSource = "routine_run"
)

type OpenMausBotTaskFeedItem struct {
	// Private source bindings for owner-checked detail reads. Never copied into the feed DTO.
	runtimeBotID          string
	assignmentID          string
	startedAt, finishedAt *int64
	ID                    string
	Source                OpenMausBotTaskFeedSource
	BotID                 string
	BotName               string
	Title                 string
	Status                string
	StatusDetail          string
	UpdatedAt             *time.Time
	ThreadID              string
	ConversationID        string
	MainBotID             string
	MainConversationID    string
	DelegationID          string
	RoutineID             string
	RoutineRunID          string
	WaitingOn             *OpenMausBotTaskWaitingOn
	Why                   string
}

type OpenMausBotTaskFeedPage struct {
	Items     []OpenMausBotTaskFeedItem
	Truncated bool
	AsOf      time.Time
}

// ListTaskFeed returns work records owned by the caller across all mapped Bots,
// or one owner-verified Bot when botID is provided. Ordinary conversations are
// excluded unless OpenMausBot supplies an explicit work marker.
func (s *OpenMausBotService) ListTaskFeed(ctx context.Context, principal identity.Principal, botID string) (OpenMausBotTaskFeedPage, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotTaskFeedPage{}, err
	}
	if botID != "" && !domain.ValidBotProfileID(botID) {
		return OpenMausBotTaskFeedPage{}, domain.InvalidArgument("bot_id", "Bot id is invalid")
	}

	var bots []OpenMausBot
	if botID != "" {
		bot, err := s.activeBot(ctx, principal.UserID, botID)
		if err != nil {
			return OpenMausBotTaskFeedPage{}, err
		}
		if bot.OwnerID != principal.UserID {
			return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot ownership mapping is invalid")
		}
		bots = []OpenMausBot{bot}
	} else {
		var err error
		bots, err = s.List(ctx, principal)
		if err != nil {
			return OpenMausBotTaskFeedPage{}, err
		}
	}

	taskRuntime, ok := s.runtime.(OpenMausBotTaskRuntime)
	if !ok {
		return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot task reads are unavailable")
	}
	routineRuntime, ok := s.runtime.(OpenMausBotRoutineRuntime)
	if !ok {
		return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot routine reads are unavailable")
	}

	// A child work thread belongs to the collaborator. Its opener, if still
	// accessible, belongs to the main Bot and must be resolved independently.
	// Cache each owner's thread map once for this snapshot, including filtered reads.
	byBot := make(map[string]map[string]string)
	conversationsFor := func(bot OpenMausBot) (map[string]string, error) {
		if cached, ok := byBot[bot.ID]; ok {
			return cached, nil
		}
		conversationIDs := make(map[string]string)
		conversations, conversationErr := s.conversationStore.ListOpenMausBotConversations(ctx, principal.UserID, bot.ID)
		if conversationErr != nil {
			return nil, conversationErr
		}
		for _, conversation := range conversations {
			if conversation.OwnerID != principal.UserID || conversation.BotID != bot.ID ||
				conversation.State != OpenMausBotConversationActive || conversation.RuntimeID == "" {
				continue
			}
			if existing, found := conversationIDs[conversation.RuntimeID]; found && existing != conversation.ID {
				return nil, domain.NewError(domain.CodeConflict, "OpenMausBot conversation mapping is ambiguous")
			}
			conversationIDs[conversation.RuntimeID] = conversation.ID
		}

		byBot[bot.ID] = conversationIDs
		return conversationIDs, nil
	}
	var owners map[string]OpenMausBot
	resolveParent := func(task OpenMausBotRuntimeTask) (string, string, error) {
		if task.OpenedByBotID == "" || task.OpenedByThreadID == "" {
			return "", "", nil
		}
		if owners == nil {
			mapped := bots
			if botID != "" {
				var err error
				mapped, err = s.store.ListOpenMausBots(ctx, principal.UserID)
				if err != nil {
					return "", "", err
				}
			}
			owners = make(map[string]OpenMausBot, len(mapped))
			for _, candidate := range mapped {
				if candidate.OwnerID != principal.UserID || candidate.State != OpenMausBotActive || candidate.RuntimeID == "" {
					continue
				}
				if prior, ok := owners[candidate.RuntimeID]; ok && prior.ID != candidate.ID {
					return "", "", domain.NewError(domain.CodeConflict, "OpenMausBot task owner is ambiguous")
				}
				owners[candidate.RuntimeID] = candidate
			}
		}
		parent, found := owners[task.OpenedByBotID]
		if !found {
			return "", "", nil
		}
		threads, err := conversationsFor(parent)
		return parent.ID, threads[task.OpenedByThreadID], err
	}

	asOf := time.Now().UTC()
	cutoff := asOf.Add(-openMausBotTaskFeedHistoryWindow)
	items := make([]OpenMausBotTaskFeedItem, 0)
	truncated := false
	seenIDs := make(map[string]struct{})
	for _, bot := range bots {
		if bot.OwnerID != principal.UserID || bot.State != OpenMausBotActive || bot.RuntimeID == "" {
			return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot ownership mapping is invalid")
		}

		taskSnapshot, snapshotErr := taskRuntime.GetOpenMausBotTaskSnapshot(ctx, principal.UserID, bot.RuntimeID)
		if snapshotErr != nil {
			return OpenMausBotTaskFeedPage{}, openMausBotUnavailable(snapshotErr)
		}
		if taskSnapshot.BotID != bot.RuntimeID {
			return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different task Bot identity")
		}
		truncated = truncated || taskSnapshot.Truncated

		conversationIDs, conversationErr := conversationsFor(bot)
		if conversationErr != nil {
			return OpenMausBotTaskFeedPage{}, conversationErr
		}

		routineSnapshot, routineErr := routineRuntime.ListOpenMausBotRoutineSnapshot(ctx, principal.UserID, bot.RuntimeID)
		if routineErr != nil {
			return OpenMausBotTaskFeedPage{}, openMausBotUnavailable(routineErr)
		}
		if routineSnapshot.BotID != bot.RuntimeID {
			return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different routine Bot identity")
		}
		truncated = truncated || routineSnapshot.Truncated

		routineNames := make(map[string]string, len(routineSnapshot.Routines))
		for _, routine := range routineSnapshot.Routines {
			if routine.BotID != bot.RuntimeID || routine.Target != "bot" || !validOpenMausBotRoutineID(routine.ID) ||
				!utf8.ValidString(routine.Name) {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine identity")
			}
			name := boundedOpenMausBotTaskText(routine.Name, 120)
			if name == "" {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an unnamed routine")
			}
			if _, duplicate := routineNames[routine.ID]; duplicate {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine identity is ambiguous")
			}
			routineNames[routine.ID] = name
		}

		routineThreads := make(map[string]OpenMausBotRuntimeTask)
		seenThreadIDs := make(map[string]struct{}, len(taskSnapshot.Tasks))
		for _, task := range taskSnapshot.Tasks {
			if !validOpenMausBotTaskFeedThreadID(task.ThreadID) {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid task thread id")
			}
			if _, duplicate := seenThreadIDs[task.ThreadID]; duplicate {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot task thread identity is ambiguous")
			}
			seenThreadIDs[task.ThreadID] = struct{}{}
			if task.RoutineRunID == "" {
				continue
			}
			if _, duplicate := routineThreads[task.RoutineRunID]; duplicate {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine run thread identity is ambiguous")
			}
			routineThreads[task.RoutineRunID] = task
		}

		runIDs := make(map[string]struct{}, len(routineSnapshot.Runs))
		for _, run := range routineSnapshot.Runs {
			if run.BotID != bot.RuntimeID {
				continue
			}
			if _, found := routineNames[run.RoutineID]; !found {
				continue
			}
			if !validOpenMausBotRoutineID(run.ID) || !validOpenMausBotRoutineTimestamp(run.ScheduledAt) ||
				!validOpenMausBotRoutineOptionalTimestamp(run.StartedAt) || !validOpenMausBotRoutineOptionalTimestamp(run.FinishedAt) {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid routine run")
			}
			if _, duplicate := runIDs[run.ID]; duplicate {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot routine run identity is ambiguous")
			}
			runIDs[run.ID] = struct{}{}
			status, detail := routineTaskFeedStatus(run.Status)
			updatedAt := latestRoutineTaskFeedTime(run)
			if status != "running" && updatedAt != nil && updatedAt.Before(cutoff) {
				continue
			}
			if updatedAt == nil {
				truncated = true
			}
			item := OpenMausBotTaskFeedItem{
				ID: taskFeedItemID(bot.ID, string(OpenMausBotTaskFeedRoutineRun), run.ID), Source: OpenMausBotTaskFeedRoutineRun,
				BotID: bot.ID, BotName: boundedOpenMausBotTaskText(bot.Name, 80), Title: routineNames[run.RoutineID],
				runtimeBotID: bot.RuntimeID, startedAt: run.StartedAt, finishedAt: run.FinishedAt,
				Status: status, StatusDetail: detail, UpdatedAt: updatedAt, RoutineID: run.RoutineID, RoutineRunID: run.ID,
			}
			if task, linked := routineThreads[run.ID]; linked {
				item.ThreadID = task.ThreadID
				item.ConversationID = conversationIDs[task.ThreadID]
			}
			items = append(items, item)
		}

		for _, task := range taskSnapshot.Tasks {
			if task.RoutineRunID != "" {
				// RoutineRun is the canonical record for this thread. Do not emit a
				// second WireTask row, even when the run is outside the 7-day window.
				continue
			}
			if task.OpenedByKind == "pair" {
				continue
			}
			if task.Handoff == nil && task.OpenedByKind != "work" && !task.OpenedByOneShot && !task.Outside && !task.BotAPI {
				continue
			}

			source := OpenMausBotTaskFeedWireTask
			status, detail := wireTaskFeedStatus(task)
			var waitingOn *OpenMausBotTaskWaitingOn
			why := ""
			if task.Handoff != nil {
				source = OpenMausBotTaskFeedHandoff
				status, detail = handoffTaskFeedStatus(task.Handoff.State)
				waitingOn = boundedTaskFeedWaiter(task.Handoff.WaitingOn)
				why = boundedOpenMausBotTaskText(task.Handoff.Why, 160)
			}

			updatedAt := latestWireTaskFeedTime(task)
			if status != "running" && updatedAt != nil && updatedAt.Before(cutoff) {
				continue
			}
			if updatedAt == nil {
				truncated = true
			}
			threadID := task.ThreadID
			item := OpenMausBotTaskFeedItem{
				ID: taskFeedItemID(bot.ID, string(source), feedTaskStableSourceID(task, source)), Source: source,
				BotID: bot.ID, BotName: boundedOpenMausBotTaskText(bot.Name, 80), Title: boundedOpenMausBotTaskText(task.Title, openMausBotTaskFeedTextLimit),
				runtimeBotID: bot.RuntimeID, startedAt: task.CreatedAt,
				Status: status, StatusDetail: detail, UpdatedAt: updatedAt, ThreadID: threadID, ConversationID: conversationIDs[threadID],
				WaitingOn: waitingOn, Why: why,
			}
			if item.Title == "" {
				item.Title = "未命名任务"
			}
			if task.Handoff != nil {
				// A reused work thread's creation date is not the start of this assignment.
				item.assignmentID, item.startedAt = task.Handoff.ID, nil
				if status == "ended" {
					item.finishedAt = &task.Handoff.At
				}
				mainBotID, mainConversationID, err := resolveParent(task)
				if err != nil {
					return OpenMausBotTaskFeedPage{}, err
				}
				if mainConversationID != "" {
					item.MainBotID, item.MainConversationID, item.DelegationID = mainBotID, mainConversationID, task.Handoff.ID
				}
			}
			if _, duplicate := seenIDs[item.ID]; duplicate {
				return OpenMausBotTaskFeedPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot task feed identity is ambiguous")
			}
			seenIDs[item.ID] = struct{}{}
			items = append(items, item)
		}
	}

	sortOpenMausBotTaskFeed(items)
	return OpenMausBotTaskFeedPage{Items: items, Truncated: truncated, AsOf: asOf}, nil
}

func taskFeedItemID(botID, source, sourceID string) string {
	return botID + ":" + source + ":" + sourceID
}

func feedTaskStableSourceID(task OpenMausBotRuntimeTask, source OpenMausBotTaskFeedSource) string {
	if source == OpenMausBotTaskFeedHandoff && task.Handoff != nil {
		return task.Handoff.ID
	}
	return task.ThreadID
}

func latestWireTaskFeedTime(task OpenMausBotRuntimeTask) *time.Time {
	var latest int64
	if task.UpdatedAt != nil && validOpenMausBotRoutineTimestamp(*task.UpdatedAt) {
		latest = *task.UpdatedAt
	}
	if task.Handoff != nil && validOpenMausBotRoutineTimestamp(task.Handoff.At) && task.Handoff.At > latest {
		latest = task.Handoff.At
	}
	if task.CreatedAt != nil && validOpenMausBotRoutineTimestamp(*task.CreatedAt) && *task.CreatedAt > latest {
		latest = *task.CreatedAt
	}
	if latest == 0 {
		return nil
	}
	value := time.UnixMilli(latest).UTC()
	return &value
}

func latestRoutineTaskFeedTime(run OpenMausBotRuntimeRoutineRun) *time.Time {
	value := run.ScheduledAt
	if run.StartedAt != nil && *run.StartedAt > value {
		value = *run.StartedAt
	}
	if run.FinishedAt != nil && *run.FinishedAt > value {
		value = *run.FinishedAt
	}
	if !validOpenMausBotRoutineTimestamp(value) {
		return nil
	}
	result := time.UnixMilli(value).UTC()
	return &result
}

func handoffTaskFeedStatus(state string) (string, string) {
	switch state {
	case "claimed", "working", "waiting":
		return "running", state
	case "done", "failed":
		return "ended", state
	default:
		return "unknown", "unknown"
	}
}

func routineTaskFeedStatus(state string) (string, string) {
	switch state {
	case "queued", "running", "waiting":
		return "running", state
	case "completed", "failed", "cancelled", "missed":
		return "ended", state
	default:
		return "unknown", "unknown"
	}
}

func wireTaskFeedStatus(task OpenMausBotRuntimeTask) (string, string) {
	if task.Busy && task.Activity == "working" {
		return "running", "working"
	}
	if task.Busy && task.Activity == "waiting-on-you" {
		return "running", "waiting"
	}
	if task.ClosedBy {
		return "unknown", "closed"
	}
	if task.ArchivedAt != nil {
		return "unknown", "archived"
	}
	return "unknown", "unknown"
}

func boundedTaskFeedWaiter(value *OpenMausBotTaskWaitingOn) *OpenMausBotTaskWaitingOn {
	if value == nil || (value.Kind != "bot" && value.Kind != "person") {
		return nil
	}
	return &OpenMausBotTaskWaitingOn{Kind: value.Kind, Name: boundedOpenMausBotTaskText(value.Name, openMausBotTaskFeedWaiterLimit)}
}

func validOpenMausBotTaskFeedThreadID(value string) bool {
	return len(value) >= 8 && len(value) <= 128 && boundedOpenMausBotTaskID(value, 128) != ""
}

func sortOpenMausBotTaskFeed(items []OpenMausBotTaskFeedItem) {
	statusRank := func(status string) int {
		switch status {
		case "running":
			return 0
		case "ended":
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if statusRank(items[i].Status) != statusRank(items[j].Status) {
			return statusRank(items[i].Status) < statusRank(items[j].Status)
		}
		leftTime, rightTime := time.Time{}, time.Time{}
		if items[i].UpdatedAt != nil {
			leftTime = *items[i].UpdatedAt
		}
		if items[j].UpdatedAt != nil {
			rightTime = *items[j].UpdatedAt
		}
		if !leftTime.Equal(rightTime) {
			return leftTime.After(rightTime)
		}
		return items[i].ID < items[j].ID
	})
}

// OpenMausBotTaskRuntime reads the owner's public Bot task snapshot. It does
// not expose internal capability-gated thread lists or event streams.
type OpenMausBotTaskRuntime interface {
	GetOpenMausBotTaskSnapshot(context.Context, string, string) (OpenMausBotRuntimeTaskSnapshot, error)
}

type openMausBotTaskParentHandoff struct {
	MessageID string
	ThreadID  string
	BotID     string
	Title     string
	Handoff   OpenMausBotRuntimeTaskHandoff
}

func (s *OpenMausBotService) ListDelegatedTasks(ctx context.Context, principal identity.Principal,
	botID, conversationID string) (OpenMausBotDelegatedTaskPage, error) {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskRead); err != nil {
		return OpenMausBotDelegatedTaskPage{}, err
	}
	parent, err := s.activeBot(ctx, principal.UserID, botID)
	if err != nil {
		return OpenMausBotDelegatedTaskPage{}, err
	}
	conversation, err := s.conversationStore.GetOpenMausBotConversation(ctx, principal.UserID, botID, conversationID)
	if err != nil {
		return OpenMausBotDelegatedTaskPage{}, err
	}
	if parent.OwnerID != principal.UserID || parent.ID != botID || parent.RuntimeID == "" ||
		conversation.OwnerID != principal.UserID || conversation.BotID != botID || conversation.ID != conversationID ||
		conversation.State != OpenMausBotConversationActive || conversation.RuntimeID == "" {
		return OpenMausBotDelegatedTaskPage{}, domain.NewError(domain.CodeConflict, "conversation is not active")
	}
	taskRuntime, taskOK := s.runtime.(OpenMausBotTaskRuntime)
	messageRuntime, messageOK := s.runtime.(OpenMausBotMessageRuntime)
	if !taskOK || !messageOK {
		return OpenMausBotDelegatedTaskPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot delegated task reads are unavailable")
	}
	parentPage, err := messageRuntime.ListOpenMausBotMessages(ctx, principal.UserID, parent.RuntimeID,
		conversation.RuntimeID, "", openMausBotTaskParentMessageLimit)
	if err != nil {
		return OpenMausBotDelegatedTaskPage{}, openMausBotUnavailable(err)
	}
	parentHandoffs, err := projectOpenMausBotParentHandoffs(parentPage.Items)
	if err != nil {
		return OpenMausBotDelegatedTaskPage{}, domain.NewError(domain.CodeHostNotReady, "OpenMausBot returned an invalid delegation row")
	}
	if len(parentHandoffs) == 0 {
		return OpenMausBotDelegatedTaskPage{MainBotID: botID, ConversationID: conversationID,
			Items: []OpenMausBotDelegatedTask{}, Truncated: parentPage.HasMore, AsOf: time.Now().UTC()}, nil
	}

	// Only Morde-owned Bot mappings may become collaborators in the response.
	ownerBots, err := s.List(ctx, principal)
	if err != nil {
		return OpenMausBotDelegatedTaskPage{}, err
	}
	byRuntimeID := make(map[string]OpenMausBot, len(ownerBots))
	for _, ownerBot := range ownerBots {
		if ownerBot.State != OpenMausBotActive || ownerBot.OwnerID != principal.UserID || ownerBot.RuntimeID == "" {
			continue
		}
		if existing, found := byRuntimeID[ownerBot.RuntimeID]; found && existing.ID != ownerBot.ID {
			return OpenMausBotDelegatedTaskPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot Bot ownership mapping is ambiguous")
		}
		byRuntimeID[ownerBot.RuntimeID] = ownerBot
	}

	taskSnapshots := make(map[string]OpenMausBotRuntimeTaskSnapshot)
	messagePages := make(map[string]OpenMausBotRuntimeMessagePage)
	items := make([]OpenMausBotDelegatedTask, 0, len(parentHandoffs))
	for _, handoff := range parentHandoffs {
		collaborator, mapped := byRuntimeID[handoff.BotID]
		if !mapped {
			// The parent transcript may contain a remote or no-longer-owned Bot.
			// It cannot be exposed as an actionable Morde collaborator.
			continue
		}
		item := OpenMausBotDelegatedTask{
			DelegationID: handoff.Handoff.ID, ParentMessageID: handoff.MessageID,
			CollaboratorBotID: collaborator.ID, CollaboratorName: boundedOpenMausBotTaskText(collaborator.Name, 80),
			Title: boundedOpenMausBotTaskText(handoff.Title, 512), State: delegatedState(handoff.Handoff.State),
			StateAt: unixMilliIfPositive(handoff.Handoff.At), WaitingOn: cloneOpenMausBotWaitingOn(handoff.Handoff.WaitingOn),
			Why: boundedOpenMausBotTaskText(handoff.Handoff.Why, 160), ResultVerified: false, Evidence: []OpenMausBotTaskEvidence{},
			CanStop: false, StopUnavailableWhy: "no_guarded_active_turn_snapshot",
		}
		if item.Title == "" {
			item.Title = item.CollaboratorName
		}

		snapshot, found := taskSnapshots[collaborator.RuntimeID]
		if !found {
			snapshot, err = taskRuntime.GetOpenMausBotTaskSnapshot(ctx, principal.UserID, collaborator.RuntimeID)
			if err != nil {
				return OpenMausBotDelegatedTaskPage{}, openMausBotUnavailable(err)
			}
			if snapshot.BotID != collaborator.RuntimeID {
				return OpenMausBotDelegatedTaskPage{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different collaborator identity")
			}
			taskSnapshots[collaborator.RuntimeID] = snapshot
		}
		child, associated := findOpenMausBotDelegatedChild(snapshot.Tasks, handoff, parent.RuntimeID, conversation.RuntimeID)
		if associated {
			item.DetailsAvailable = true
			item.StatusConsistent = child.Handoff != nil && delegatedState(child.Handoff.State) == item.State
			if control, ok := s.runtime.(OpenMausBotDelegationControl); ok && child.Busy && item.StatusConsistent && item.State == OpenMausBotDelegationWorking && validateConversationPrincipal(principal, identity.ScopeTaskControl) == nil {
				target := OpenMausBotDelegationTarget{BotID: collaborator.RuntimeID, ThreadID: child.ThreadID, ParentBotID: parent.RuntimeID, ParentThreadID: conversation.RuntimeID, DelegationID: item.DelegationID}
				if guard, guardErr := control.CheckOpenMausBotDelegation(ctx, principal.UserID, target, ""); guardErr == nil && ValidOpenMausBotDigest(guard) {
					item.CanStop = true
					item.StopGuard = guard
					item.StopUnavailableWhy = ""
					item.target = target
				}
			}
			if title := boundedOpenMausBotTaskText(child.Title, 512); title != "" {
				item.Title = title
			}
			key := collaborator.RuntimeID + "\x00" + child.ThreadID
			childPage, pageFound := messagePages[key]
			if !pageFound {
				childPage, err = messageRuntime.ListOpenMausBotMessages(ctx, principal.UserID, collaborator.RuntimeID,
					child.ThreadID, "", openMausBotTaskParentMessageLimit)
				if err != nil {
					return OpenMausBotDelegatedTaskPage{}, openMausBotUnavailable(err)
				}
				messagePages[key] = childPage
			}
			item.ResultReport, item.Evidence, item.EvidenceTruncated = projectOpenMausBotTaskReceipts(childPage, handoff.Handoff.ID)
			if !item.StatusConsistent || item.State == OpenMausBotDelegationFailed {
				item.ResultReport = ""
			}
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].StateAt.Equal(items[j].StateAt) {
			return items[i].StateAt.After(items[j].StateAt)
		}
		return items[i].DelegationID < items[j].DelegationID
	})
	truncated := parentPage.HasMore
	if len(items) > 100 {
		items = items[:100]
		truncated = true
	}
	return OpenMausBotDelegatedTaskPage{MainBotID: botID, ConversationID: conversationID, Items: items,
		Truncated: truncated, AsOf: time.Now().UTC()}, nil
}

func projectOpenMausBotParentHandoffs(messages []OpenMausBotRuntimeMessage) ([]openMausBotTaskParentHandoff, error) {
	byID := make(map[string]openMausBotTaskParentHandoff)
	for _, message := range messages {
		var row struct {
			ID        string  `json:"id"`
			Role      string  `json:"role"`
			Kind      string  `json:"kind"`
			At        float64 `json:"at"`
			ThreadRef *struct {
				BotID    string `json:"botId"`
				ThreadID string `json:"threadId"`
				Title    string `json:"title"`
			} `json:"threadRef"`
			Handoff *struct {
				ID        string `json:"id"`
				State     string `json:"state"`
				WaitingOn *struct {
					Kind string `json:"kind"`
					Name string `json:"name"`
				} `json:"waitingOn"`
				Why string  `json:"why"`
				At  float64 `json:"at"`
			} `json:"handoff"`
		}
		if err := json.Unmarshal(message.Payload, &row); err != nil {
			return nil, errors.New("invalid OpenMausBot transcript message")
		}
		if row.Role != "bot" || row.Kind != "activity" || row.ThreadRef == nil || row.Handoff == nil {
			continue
		}
		if !validOpenMausBotClientMessageID(row.ID) || !validOpenMausBotThreadID(row.ThreadRef.ThreadID) ||
			!domain.ValidBotProfileID(row.ThreadRef.BotID) || !validOpenMausBotRequestID(row.Handoff.ID) ||
			math.IsNaN(row.Handoff.At) || math.IsInf(row.Handoff.At, 0) || row.Handoff.At < 0 {
			return nil, errors.New("invalid OpenMausBot delegation identity or state")
		}
		waiting := projectOpenMausBotTaskWait(row.Handoff.WaitingOn)
		if row.Handoff.WaitingOn != nil && waiting == nil {
			return nil, errors.New("invalid OpenMausBot handoff waiter")
		}
		state := row.Handoff.State
		if !validDelegatedTaskState(state) {
			state = string(OpenMausBotDelegationUnknown)
		}
		handoff := OpenMausBotRuntimeTaskHandoff{ID: row.Handoff.ID, State: state,
			WaitingOn: waiting, Why: boundedOpenMausBotTaskText(row.Handoff.Why, 160), At: int64(row.Handoff.At)}
		candidate := openMausBotTaskParentHandoff{MessageID: row.ID, BotID: row.ThreadRef.BotID,
			ThreadID: row.ThreadRef.ThreadID, Title: boundedOpenMausBotTaskText(row.ThreadRef.Title, 512), Handoff: handoff}
		if previous, found := byID[handoff.ID]; !found || handoff.At >= previous.Handoff.At {
			byID[handoff.ID] = candidate
		}
	}
	result := make([]openMausBotTaskParentHandoff, 0, len(byID))
	for _, value := range byID {
		result = append(result, value)
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Handoff.At != result[j].Handoff.At {
			return result[i].Handoff.At > result[j].Handoff.At
		}
		return result[i].Handoff.ID < result[j].Handoff.ID
	})
	return result, nil
}

func findOpenMausBotDelegatedChild(tasks []OpenMausBotRuntimeTask, parent openMausBotTaskParentHandoff,
	parentBotID, parentThreadID string) (OpenMausBotRuntimeTask, bool) {
	for _, task := range tasks {
		if task.ThreadID == parent.ThreadID && task.OpenedByBotID == parentBotID && task.OpenedByThreadID == parentThreadID &&
			task.Handoff != nil && task.Handoff.ID == parent.Handoff.ID {
			return task, true
		}
	}
	return OpenMausBotRuntimeTask{}, false
}

func projectOpenMausBotTaskReceipts(page OpenMausBotRuntimeMessagePage, delegationID string) (string, []OpenMausBotTaskEvidence, bool) {
	var report string
	evidence := make([]OpenMausBotTaskEvidence, 0, openMausBotTaskEvidenceLimit)
	truncated := page.HasMore
	inScope := !page.HasMore
	if page.ActiveLeafID != nil {
		// The report and timeline must follow the same active branch. For
		// branch-aware pages require this assignment's opening marker too.
		inScope, truncated = false, true
		wanted := *page.ActiveLeafID
		branch := make([]OpenMausBotRuntimeMessage, 0, len(page.Items))
		for i := len(page.Items) - 1; i >= 0 && wanted != ""; i-- {
			var edge struct{ ID, ParentID string }
			if json.Unmarshal(page.Items[i].Payload, &edge) != nil || edge.ID != wanted {
				continue
			}
			branch = append(branch, page.Items[i])
			wanted = edge.ParentID
		}
		slices.Reverse(branch)
		page.Items = branch
	}
	for _, message := range page.Items {
		var row struct {
			ID            string          `json:"id"`
			Role          string          `json:"role"`
			Kind          string          `json:"kind"`
			Text          string          `json:"text"`
			TurnID        string          `json:"turnId"`
			TurnTerminal  bool            `json:"turnTerminal"`
			TurnSucceeded *bool           `json:"turnSucceeded"`
			From          json.RawMessage `json:"from"`
			RoomRequest   *struct {
				ID    string `json:"id"`
				Phase string `json:"phase"`
			} `json:"roomRequest"`
			ThreadRef json.RawMessage `json:"threadRef"`
			Handoff   json.RawMessage `json:"handoff"`
			Tool      *struct {
				Name string `json:"name"`
				OK   *bool  `json:"ok"`
			} `json:"tool"`
		}
		if json.Unmarshal(message.Payload, &row) != nil || row.Role != "bot" {
			continue
		}
		// OpenMausBot may reuse a work thread. Start a new evidence window
		// at each assignment and never present the opener's text as a reply.
		if row.RoomRequest != nil && row.RoomRequest.Phase == "request" {
			report, evidence = "", evidence[:0]
			inScope = row.RoomRequest.ID == delegationID
			truncated = !inScope
			continue
		}
		if !inScope || len(row.From) != 0 || row.RoomRequest != nil {
			continue
		}
		if row.Kind == "text" && strings.TrimSpace(row.Text) != "" &&
			(row.TurnID == "" || row.TurnTerminal) && (row.TurnSucceeded == nil || *row.TurnSucceeded) {
			// This is a Bot-written report, never proof that the work completed.
			report = boundedOpenMausBotTaskText(row.Text, openMausBotTaskReportMaxRunes)
		}
		if row.Kind != "activity" || row.Tool == nil || row.Tool.OK == nil || len(row.ThreadRef) != 0 || len(row.Handoff) != 0 ||
			!validOpenMausBotClientMessageID(row.ID) || strings.TrimSpace(row.Tool.Name) == "" {
			continue
		}
		toolName := taskToolName(row.Tool.Name)
		if toolName == "" {
			continue
		}
		if len(evidence) == openMausBotTaskEvidenceLimit {
			truncated = true
			continue
		}
		evidence = append(evidence, OpenMausBotTaskEvidence{MessageID: row.ID,
			ToolName: toolName, OK: *row.Tool.OK,
			TurnID: boundedOpenMausBotTaskID(row.TurnID, 128)})
	}
	return report, evidence, truncated
}

func delegatedState(value string) OpenMausBotDelegatedTaskState {
	if validDelegatedTaskState(value) {
		return OpenMausBotDelegatedTaskState(value)
	}
	return OpenMausBotDelegationUnknown
}

func validDelegatedTaskState(value string) bool {
	switch value {
	case "claimed", "working", "waiting", "done", "failed":
		return true
	default:
		return false
	}
}

func projectOpenMausBotTaskWait(value *struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}) *OpenMausBotTaskWaitingOn {
	if value == nil || (value.Kind != "bot" && value.Kind != "person") {
		return nil
	}
	return &OpenMausBotTaskWaitingOn{Kind: value.Kind, Name: boundedOpenMausBotTaskText(value.Name, 120)}
}

func cloneOpenMausBotWaitingOn(value *OpenMausBotTaskWaitingOn) *OpenMausBotTaskWaitingOn {
	if value == nil {
		return nil
	}
	return &OpenMausBotTaskWaitingOn{Kind: value.Kind, Name: boundedOpenMausBotTaskText(value.Name, 120)}
}

func boundedOpenMausBotTaskText(value string, maxRunes int) string {
	if !utf8.ValidString(value) {
		return ""
	}
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return value
}

func boundedOpenMausBotTaskID(value string, max int) string {
	if len(value) < 1 || len(value) > max {
		return ""
	}
	for i := range value {
		char := value[i]
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return ""
		}
	}
	return value
}

func unixMilliIfPositive(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(value).UTC()
}

type OpenMausBotDelegationTarget struct {
	BotID          string `json:"botId"`
	ThreadID       string `json:"threadId"`
	ParentBotID    string `json:"parentBotId"`
	ParentThreadID string `json:"parentThreadId"`
	DelegationID   string `json:"delegationId"`
}

// An empty guard reads the active target. A non-empty guard must match atomically at interruption.
type OpenMausBotDelegationControl interface {
	CheckOpenMausBotDelegation(context.Context, string, OpenMausBotDelegationTarget, string) (string, error)
}

func ValidOpenMausBotDigest(value string) bool {
	return len(value) == 64 && strings.Trim(value, "abcdef0123456789") == ""
}

type StopOpenMausBotDelegationCommand struct {
	BotID, ConversationID, CollaboratorBotID, DelegationID, Guard string
}

func (s *OpenMausBotService) StopDelegation(ctx context.Context, principal identity.Principal, cmd StopOpenMausBotDelegationCommand) error {
	if err := validateConversationPrincipal(principal, identity.ScopeTaskControl); err != nil {
		return err
	}
	if !ValidOpenMausBotDigest(cmd.Guard) || !validOpenMausBotRequestID(cmd.DelegationID) || !domain.ValidBotProfileID(cmd.CollaboratorBotID) {
		return domain.InvalidArgument("delegation", "Invalid delegation target")
	}
	page, err := s.ListDelegatedTasks(ctx, principal, cmd.BotID, cmd.ConversationID)
	if err != nil {
		return err
	}
	var matches []OpenMausBotDelegatedTask
	for _, item := range page.Items {
		if item.DelegationID == cmd.DelegationID {
			matches = append(matches, item)
		}
	}
	control, ok := s.runtime.(OpenMausBotDelegationControl)
	if !ok || len(matches) != 1 || !matches[0].CanStop || matches[0].StopGuard != cmd.Guard || matches[0].CollaboratorBotID != cmd.CollaboratorBotID {
		return domain.NewError(domain.CodeConflict, "Delegation is no longer active")
	}
	guard, err := control.CheckOpenMausBotDelegation(ctx, principal.UserID, matches[0].target, cmd.Guard)
	if err != nil {
		return openMausBotUnavailable(err)
	}
	if guard != cmd.Guard {
		return domain.NewError(domain.CodeConflict, "Delegation stop was not confirmed")
	}
	return nil
}
