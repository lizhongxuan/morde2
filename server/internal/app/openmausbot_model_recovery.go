package app

import (
	"context"
	"encoding/json"
	"time"

	"morde/server/internal/domain"
)

const MaxOpenMausBotResponseCiphertext = 8 << 20

type OpenMausBotModelResponseStore interface {
	RecoverOpenMausBotModelResponse(context.Context, ModelCallReservation) ([]byte, error)
}

// Bind the sealed reply to the immutable request, model connection and exact
// turn, excluding the rotating token. A renewed credential may replay only
// the same logical call after independently proving that the turn is live.
func openMausBotModelResponseAAD(r ModelCallReservation) ([]byte, error) {
	var root, routine string
	if r.OpenMausBot != nil {
		root = r.OpenMausBot.TurnID
	}
	if r.OpenMausBotRoutineCapability != nil {
		routine = r.OpenMausBotRoutineCapability.TurnID
	}
	return json.Marshal([]any{"openmausbot.response.v1", r.OwnerID, r.Source, root, routine, r.CoordinationTurnID,
		r.CallID, r.RequestDigest, r.ModelID, r.ProviderEndpoint, r.ProviderModel, r.PersonalModel, r.ConnectionVersion.UTC().Format(time.RFC3339Nano)})
}

func sealOpenMausBotModelResponse(sealer *Sealer, r ModelCallReservation, response ModelResponse) ([]byte, error) {
	aad, err := openMausBotModelResponseAAD(r)
	if err != nil {
		return nil, err
	}
	// ModelResponse excludes internal evidence, reasoning and provider secrets
	// from JSON. Only the text, tool calls, stop reason and actual usage survive.
	data, err := json.Marshal(response)
	if err != nil {
		return nil, err
	}
	sealed, err := sealer.SealWithAAD(data, aad)
	if err != nil || len(sealed) > MaxOpenMausBotResponseCiphertext {
		return nil, domain.NewError(domain.CodeInvalidState, "model result cannot be stored safely")
	}
	return sealed, nil
}

func (s *ModelGatewayService) recoverOpenMausBotModelResponse(ctx context.Context, r ModelCallReservation) (ModelResponse, bool, error) {
	store, ok := s.store.(OpenMausBotModelResponseStore)
	if !ok || s.responseSealer == nil {
		return ModelResponse{}, false, nil
	}
	sealed, err := store.RecoverOpenMausBotModelResponse(ctx, r)
	if err != nil || len(sealed) == 0 {
		return ModelResponse{}, false, err
	}
	aad, err := openMausBotModelResponseAAD(r)
	if err != nil {
		return ModelResponse{}, false, err
	}
	data, err := s.responseSealer.OpenWithAAD(sealed, aad)
	var result ModelResponse
	if err != nil || json.Unmarshal(data, &result) != nil || !result.Usage.Known {
		return ModelResponse{}, false, domain.NewError(domain.CodeInvalidState, "model result cannot be verified")
	}
	return result, true, nil
}
