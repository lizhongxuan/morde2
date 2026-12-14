package gateway

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"

	"morde/server/internal/app"
)

const coordinationExecutionPath = "/api/morde/coordination-executions/"

func (m *OpenMausBotManager) CoordinationExecution(ctx context.Context, ownerID, executionID, bridge string) (app.OpenMausBotCoordinationExecution, error) {
	var row app.OpenMausBotCoordinationExecution
	state, _, err := m.stateForUser(ownerID)
	if err != nil || !validOpenMausBotThreadID(executionID) || (bridge != "" &&
		(!validOpenMausBotCapability(bridge) || subtle.ConstantTimeCompare([]byte(bridge), []byte(state.Capability)) != 1)) {
		return row, errors.New("invalid coordination bridge")
	}
	body, status, running, err := m.doForRunningUser(ctx, ownerID, http.MethodGet, coordinationExecutionPath+executionID)
	current, _, stateErr := m.stateForUser(ownerID)
	if err != nil || status != http.StatusOK || !running || stateErr != nil || current != state ||
		decodeOpenMausBotJSON(body, &row) != nil || row.ExecutionID != executionID {
		return app.OpenMausBotCoordinationExecution{}, errors.New("coordination execution unavailable")
	}
	return row, nil
}
