package gateway

import (
	"context"
	"crypto/subtle"
	"errors"

	"morde/server/internal/app"
)

func (m *OpenMausBotManager) CheckOpenMausBotRenewal(ctx context.Context, value app.OpenMausBotModelCapability, bridge string) error {
	state, _, err := m.stateForUser(value.OwnerID)
	if err != nil || !validOpenMausBotCapability(bridge) || subtle.ConstantTimeCompare([]byte(bridge), []byte(state.Capability)) != 1 {
		return errors.New("invalid renewal bridge")
	}
	snapshot, err := m.guardedRequestSnapshot(ctx, value.OwnerID, value.RuntimeBotID, value.RuntimeConversationID, value.SendID)
	current, _, stateErr := m.stateForUser(value.OwnerID)
	if err != nil || stateErr != nil || current != state || (snapshot.Phase != "working" && snapshot.Phase != "waiting") ||
		snapshot.MessageID != value.RuntimeMessageID || snapshot.ExecutionID == nil || *snapshot.ExecutionID != value.RuntimeExecutionID {
		return errors.New("inactive model execution")
	}
	return nil
}
