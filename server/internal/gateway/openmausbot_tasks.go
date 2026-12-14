package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const openMausBotTaskSnapshotLimit = 10_000

// GetOpenMausBotTaskSnapshot uses the same owner-isolated public Bot read as
// Morde's existing Bot adapter. It intentionally does not call
// /api/internal/threads, whose rows require an upstream agent capability.
func (m *OpenMausBotManager) GetOpenMausBotTaskSnapshot(ctx context.Context, ownerID, botID string) (app.OpenMausBotRuntimeTaskSnapshot, error) {
	if !domain.ValidBotProfileID(botID) {
		return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot Bot id is invalid")
	}
	response, status, err := m.doForUser(ctx, ownerID, http.MethodGet, "/api/bots/"+botID+"?messages=0", nil)
	if err != nil {
		return app.OpenMausBotRuntimeTaskSnapshot{}, err
	}
	if status == http.StatusNotFound {
		return app.OpenMausBotRuntimeTaskSnapshot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if status != http.StatusOK {
		return app.OpenMausBotRuntimeTaskSnapshot{}, fmt.Errorf("OpenMausBot task snapshot read returned status %d", status)
	}
	var envelope struct {
		Bot struct {
			ID    string `json:"id"`
			Tasks []struct {
				ThreadID     string `json:"threadId"`
				Title        string `json:"title"`
				Busy         bool   `json:"busy"`
				Activity     string `json:"activity"`
				CreatedAt    *int64 `json:"createdAt"`
				UpdatedAt    *int64 `json:"updatedAt"`
				ArchivedAt   *int64 `json:"archivedAt"`
				RoutineRunID string `json:"routineRunId"`
				Outside      bool   `json:"outside"`
				BotAPI       bool   `json:"botApi"`
				OpenedBy     *struct {
					BotID    string `json:"botId"`
					ThreadID string `json:"threadId"`
					Kind     string `json:"kind"`
					OneShot  bool   `json:"oneShot"`
				} `json:"openedBy"`
				ClosedBy *struct {
					BotID string `json:"botId"`
				} `json:"closedBy"`
				Handoff *struct {
					ID        string `json:"id"`
					State     string `json:"state"`
					WaitingOn *struct {
						Kind string `json:"kind"`
						Name string `json:"name"`
					} `json:"waitingOn"`
					Why string `json:"why"`
					At  int64  `json:"at"`
				} `json:"handoff"`
			} `json:"tasks"`
		} `json:"bot"`
	}
	if err := decodeOpenMausBotJSON(response, &envelope); err != nil {
		return app.OpenMausBotRuntimeTaskSnapshot{}, fmt.Errorf("decode OpenMausBot task snapshot: %w", err)
	}
	if envelope.Bot.ID != botID {
		return app.OpenMausBotRuntimeTaskSnapshot{}, domain.NewError(domain.CodeConflict, "OpenMausBot returned a different Bot identity")
	}
	snapshot := app.OpenMausBotRuntimeTaskSnapshot{BotID: envelope.Bot.ID, Tasks: make([]app.OpenMausBotRuntimeTask, 0, min(len(envelope.Bot.Tasks), openMausBotTaskSnapshotLimit))}
	for _, wireTask := range envelope.Bot.Tasks {
		if !validOpenMausBotThreadID(wireTask.ThreadID) {
			return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot returned an invalid task thread id")
		}
		if !validOpenMausBotTaskOptionalTimestamp(wireTask.CreatedAt) || !validOpenMausBotTaskOptionalTimestamp(wireTask.UpdatedAt) ||
			!validOpenMausBotTaskOptionalTimestamp(wireTask.ArchivedAt) {
			return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot returned an invalid task timestamp")
		}
		if wireTask.RoutineRunID != "" && !validOpenMausBotRequestID(wireTask.RoutineRunID) {
			return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot returned an invalid routine run reference")
		}
		task := app.OpenMausBotRuntimeTask{ThreadID: wireTask.ThreadID, Title: strings.TrimSpace(wireTask.Title),
			Busy: wireTask.Busy, Activity: validOpenMausBotTaskActivity(wireTask.Activity), CreatedAt: wireTask.CreatedAt,
			UpdatedAt: wireTask.UpdatedAt, ArchivedAt: wireTask.ArchivedAt, Outside: wireTask.Outside,
			BotAPI: wireTask.BotAPI, RoutineRunID: wireTask.RoutineRunID}
		if wireTask.OpenedBy != nil {
			if wireTask.OpenedBy.BotID != "" && !domain.ValidBotProfileID(wireTask.OpenedBy.BotID) {
				return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot returned an invalid task opener Bot id")
			}
			if wireTask.OpenedBy.ThreadID != "" && !validOpenMausBotThreadID(wireTask.OpenedBy.ThreadID) {
				return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot returned an invalid task opener thread id")
			}
			task.OpenedByBotID = wireTask.OpenedBy.BotID
			task.OpenedByThreadID = wireTask.OpenedBy.ThreadID
			task.OpenedByKind = wireTask.OpenedBy.Kind
			task.OpenedByOneShot = wireTask.OpenedBy.OneShot
		}
		if wireTask.ClosedBy != nil {
			if !domain.ValidBotProfileID(wireTask.ClosedBy.BotID) {
				return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot returned an invalid task closer Bot id")
			}
			task.ClosedBy = true
		}
		if wireTask.Handoff != nil {
			if !validOpenMausBotRequestID(wireTask.Handoff.ID) {
				return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot returned an invalid task handoff id")
			}
			handoff := &app.OpenMausBotRuntimeTaskHandoff{ID: wireTask.Handoff.ID, State: wireTask.Handoff.State,
				Why: strings.TrimSpace(wireTask.Handoff.Why), At: wireTask.Handoff.At}
			if wireTask.Handoff.WaitingOn != nil {
				if wireTask.Handoff.WaitingOn.Kind != "bot" && wireTask.Handoff.WaitingOn.Kind != "person" {
					return app.OpenMausBotRuntimeTaskSnapshot{}, errors.New("OpenMausBot returned an invalid handoff waiter")
				}
				handoff.WaitingOn = &app.OpenMausBotTaskWaitingOn{Kind: wireTask.Handoff.WaitingOn.Kind,
					Name: strings.TrimSpace(wireTask.Handoff.WaitingOn.Name)}
			}
			task.Handoff = handoff
		}
		snapshot.Tasks = append(snapshot.Tasks, task)
	}
	workTasks := snapshot.Tasks[:0]
	for _, task := range snapshot.Tasks {
		if openMausBotTaskIsExplicitWork(task) {
			workTasks = append(workTasks, task)
		}
	}
	snapshot.Tasks = workTasks
	if len(snapshot.Tasks) > openMausBotTaskSnapshotLimit {
		sort.SliceStable(snapshot.Tasks, func(i, j int) bool {
			leftRank, rightRank := openMausBotTaskRunningRank(snapshot.Tasks[i]), openMausBotTaskRunningRank(snapshot.Tasks[j])
			if leftRank != rightRank {
				return leftRank < rightRank
			}
			leftAt, rightAt := openMausBotTaskUpdatedAt(snapshot.Tasks[i]), openMausBotTaskUpdatedAt(snapshot.Tasks[j])
			if leftAt != rightAt {
				return leftAt > rightAt
			}
			return snapshot.Tasks[i].ThreadID < snapshot.Tasks[j].ThreadID
		})
		snapshot.Tasks = snapshot.Tasks[:openMausBotTaskSnapshotLimit]
		snapshot.Truncated = true
	}
	return snapshot, nil
}

func validOpenMausBotTaskActivity(value string) string {
	switch value {
	case "working", "waiting-on-you", "idle", "no-signal", "dead", "parked.computer":
		return value
	default:
		return ""
	}
}

func validOpenMausBotTaskOptionalTimestamp(value *int64) bool {
	return value == nil || (*value > 0 && *value <= 253402300799999)
}

func openMausBotTaskIsExplicitWork(task app.OpenMausBotRuntimeTask) bool {
	if task.OpenedByKind == "pair" {
		return false
	}
	return task.Handoff != nil || task.OpenedByKind == "work" || task.OpenedByOneShot || task.Outside || task.BotAPI || task.RoutineRunID != ""
}

func openMausBotTaskRunningRank(task app.OpenMausBotRuntimeTask) int {
	if task.Handoff != nil {
		switch task.Handoff.State {
		case "claimed", "working", "waiting":
			return 0
		case "done", "failed":
			return 1
		default:
			return 2
		}
	}
	if task.Busy && (task.Activity == "working" || task.Activity == "waiting-on-you") {
		return 0
	}
	return 2
}

func openMausBotTaskUpdatedAt(task app.OpenMausBotRuntimeTask) int64 {
	var updatedAt int64
	if task.UpdatedAt != nil && *task.UpdatedAt > updatedAt {
		updatedAt = *task.UpdatedAt
	}
	if task.Handoff != nil && task.Handoff.At > updatedAt {
		updatedAt = task.Handoff.At
	}
	if task.CreatedAt != nil && *task.CreatedAt > updatedAt {
		updatedAt = *task.CreatedAt
	}
	return updatedAt
}

func (m *OpenMausBotManager) CheckOpenMausBotDelegation(ctx context.Context, owner string, target app.OpenMausBotDelegationTarget, guard string) (string, error) {
	if !domain.ValidBotProfileID(target.BotID) || !validOpenMausBotThreadID(target.ThreadID) {
		return "", domain.InvalidArgument("delegation", "Invalid delegation target")
	}
	path := "/api/bots/" + target.BotID + "/tasks/" + target.ThreadID + "/active-delegation"
	method := http.MethodGet
	var body []byte
	if guard != "" {
		if !app.ValidOpenMausBotDigest(guard) {
			return "", domain.InvalidArgument("guard", "Invalid delegation guard")
		}
		method = http.MethodPost
		body = []byte(`{"guard":"` + guard + `"}`)
	}
	raw, status, err := m.doForUser(ctx, owner, method, path, body)
	if err != nil {
		return "", err
	}
	if status == http.StatusConflict {
		return "", domain.NewError(domain.CodeConflict, "Active delegation changed")
	}
	var result struct {
		app.OpenMausBotDelegationTarget
		Guard string `json:"guard"`
	}
	if status != http.StatusOK || decodeOpenMausBotJSON(raw, &result) != nil || result.OpenMausBotDelegationTarget != target || !app.ValidOpenMausBotDigest(result.Guard) || guard != "" && result.Guard != guard {
		return "", errors.New("unconfirmed delegation target")
	}
	return result.Guard, nil
}
