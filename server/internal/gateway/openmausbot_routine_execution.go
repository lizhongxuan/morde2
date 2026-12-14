package gateway

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"

	"morde/server/internal/app"
)

type routineExecutionSnapshot struct {
	BotID       string `json:"botId"`
	RoutineID   string `json:"routineId"`
	RunID       string `json:"runId"`
	ThreadID    string `json:"threadId"`
	Phase       string `json:"phase"`
	ExecutionID string `json:"executionId"`
	TokenDigest string `json:"tokenDigest"`
}

func (m *OpenMausBotManager) routineExecution(ctx context.Context, scope app.OpenMausBotRoutineScope) (routineExecutionSnapshot, error) {
	var row routineExecutionSnapshot
	body, status, running, err := m.doForRunningUser(ctx, scope.OwnerID, http.MethodGet, routineExecutionPath+scope.RunID)
	if err != nil || status != http.StatusOK || !running || decodeOpenMausBotJSON(body, &row) != nil ||
		row.BotID != scope.RuntimeBotID || row.RunID != scope.RunID || row.RoutineID != scope.RoutineID || row.ThreadID != scope.ThreadID {
		return routineExecutionSnapshot{}, errors.New("routine execution unavailable")
	}
	return row, nil
}

func (m *OpenMausBotManager) CheckRoutineAdmission(ctx context.Context, scope app.OpenMausBotRoutineScope, bridge string) error {
	if !validOpenMausBotCapability(bridge) {
		return errors.New("invalid routine bridge")
	}
	state, _, err := m.stateForUser(scope.OwnerID)
	if err != nil || subtle.ConstantTimeCompare([]byte(bridge), []byte(state.Capability)) != 1 {
		return errors.New("invalid routine bridge")
	}
	row, err := m.routineExecution(ctx, scope)
	current, _, stateErr := m.stateForUser(scope.OwnerID)
	if err != nil || stateErr != nil || current != state || row.Phase != "authorizing" ||
		row.ExecutionID != "" || row.TokenDigest != "" {
		return errors.New("routine is not awaiting authorization")
	}
	return nil
}

func (m *OpenMausBotManager) ActiveRoutineExecution(ctx context.Context, scope app.OpenMausBotRoutineScope, digest [32]byte) (string, error) {
	row, err := m.routineExecution(ctx, scope)
	if err != nil || row.Phase != "working" || !validOpenMausBotThreadID(row.ExecutionID) ||
		subtle.ConstantTimeCompare([]byte(row.TokenDigest), []byte(hex.EncodeToString(digest[:]))) != 1 {
		return "", errors.New("routine is not executing")
	}
	return row.ExecutionID, nil
}
