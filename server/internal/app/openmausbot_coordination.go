package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"morde/server/internal/domain"
)

const OpenMausBotCoordinationPrefix = "morde-coordination-model-cap-v1."

type OpenMausBotCoordinationExecution struct {
	RootDigest    string `json:"rootDigest"`
	RootID        string `json:"rootId"`
	RootBotID     string `json:"rootBotId"`
	RootThreadID  string `json:"rootThreadId"`
	RootMessageID string `json:"rootMessageId"`
	SendID        string `json:"sendId"`
	Kind          string `json:"kind"`
	NodeID        string `json:"nodeId"`
	BotID         string `json:"botId"`
	ThreadID      string `json:"threadId"`
	ExecutionID   string `json:"executionId"`
	TokenDigest   string `json:"tokenDigest"`
	MessageDigest string `json:"messageDigest"`
}

type OpenMausBotCoordinationGrant struct {
	Capability string   `json:"capability,omitempty"`
	BotIDs     []string `json:"botIds,omitempty"`
}

type OpenMausBotCoordinationStore interface {
	GetOpenMausBotModelCapability(context.Context, []byte) (OpenMausBotModelCapability, error)
	CoordinationTargets(context.Context, OpenMausBotModelCapability, []byte) ([]string, error)
	CreateCoordinationTurn(context.Context, OpenMausBotModelCapability, OpenMausBotCoordinationExecution, []byte) error
	ReadCoordinationTurn(context.Context, []byte) (string, string, OpenMausBotCoordinationExecution, error)
}

type OpenMausBotCoordinationRuntime interface {
	CoordinationExecution(context.Context, string, string, string) (OpenMausBotCoordinationExecution, error)
}

type OpenMausBotCoordinationAuthority struct {
	store   OpenMausBotCoordinationStore
	runtime OpenMausBotCoordinationRuntime
}

var errCoordinationUnavailable = errors.New("OpenMausBot coordination is unavailable")

func NewOpenMausBotCoordinationAuthority(store OpenMausBotCoordinationStore, runtime OpenMausBotCoordinationRuntime) (*OpenMausBotCoordinationAuthority, error) {
	if store == nil || runtime == nil {
		return nil, errCoordinationUnavailable
	}
	return &OpenMausBotCoordinationAuthority{store: store, runtime: runtime}, nil
}

func (a *OpenMausBotCoordinationAuthority) root(ctx context.Context, ownerID string, e OpenMausBotCoordinationExecution) (OpenMausBotModelCapability, error) {
	digest, err := hex.DecodeString(e.RootDigest)
	if err != nil || len(digest) != 32 || !validOpenMausBotThreadID(e.RootID) || !validOpenMausBotThreadID(e.RootMessageID) ||
		!validOpenMausBotThreadID(e.NodeID) || !validOpenMausBotThreadID(e.ExecutionID) ||
		!validOpenMausBotThreadID(e.ThreadID) || !domain.ValidBotProfileID(e.BotID) {
		return OpenMausBotModelCapability{}, errCoordinationUnavailable
	}
	root, err := a.store.GetOpenMausBotModelCapability(ctx, digest)
	if err != nil || !validOpenMausBotModelCapability(root) || root.OwnerID != ownerID || root.SendID != e.SendID ||
		root.RuntimeConversationID != e.RootThreadID || root.RuntimeBotID != e.RootBotID ||
		root.RuntimeMessageID != e.RootMessageID || root.RuntimeExecutionID != e.RootID {
		return OpenMausBotModelCapability{}, errCoordinationUnavailable
	}
	same := e.NodeID == e.RootID && e.ThreadID == e.RootThreadID && e.BotID == e.RootBotID
	switch {
	case e.Kind == "root" && same && e.ExecutionID == e.RootID:
	case e.Kind == "wake" && same && e.ExecutionID != e.RootID:
	case e.Kind == "child" && e.NodeID != e.RootID && e.ThreadID != e.RootThreadID && e.BotID != e.RootBotID && e.ExecutionID != e.RootID:
	default:
		return OpenMausBotModelCapability{}, errCoordinationUnavailable
	}
	return root, nil
}

func (a *OpenMausBotCoordinationAuthority) Authorize(ctx context.Context, ownerID, executionID, bridge string) (OpenMausBotCoordinationGrant, error) {
	var grant OpenMausBotCoordinationGrant
	if a == nil || !domain.ValidUserID(ownerID) || !validOpenMausBotThreadID(executionID) || bridge == "" {
		return grant, errCoordinationUnavailable
	}
	e, err := a.runtime.CoordinationExecution(ctx, ownerID, executionID, bridge)
	if err != nil || e.ExecutionID != executionID || e.TokenDigest != "" {
		return grant, errCoordinationUnavailable
	}
	root, err := a.root(ctx, ownerID, e)
	if err != nil {
		return grant, err
	}
	if e.Kind == "root" {
		digest, err := hex.DecodeString(e.MessageDigest)
		if err != nil || len(digest) != 32 {
			return grant, errCoordinationUnavailable
		}
		grant.BotIDs, err = a.store.CoordinationTargets(ctx, root, digest)
		return grant, err
	}
	var key [32]byte
	if _, err = rand.Read(key[:]); err != nil {
		return grant, err
	}
	token := OpenMausBotCoordinationPrefix + base64.RawURLEncoding.EncodeToString(key[:])
	digest := sha256.Sum256([]byte(token))
	if err := a.store.CreateCoordinationTurn(ctx, root, e, digest[:]); err != nil {
		return grant, err
	}
	grant.Capability = token
	return grant, nil
}

func (a *OpenMausBotCoordinationAuthority) BindActive(ctx context.Context, token string) (OpenMausBotModelCapability, string, error) {
	var empty OpenMausBotModelCapability
	if a == nil || !strings.HasPrefix(token, OpenMausBotCoordinationPrefix) || len(token) != len(OpenMausBotCoordinationPrefix)+43 {
		return empty, "", errCoordinationUnavailable
	}
	digest := sha256.Sum256([]byte(token))
	id, ownerID, expected, err := a.store.ReadCoordinationTurn(ctx, digest[:])
	if err != nil || !domain.ValidServiceInstanceID(id) || !domain.ValidUserID(ownerID) || expected.Kind == "root" ||
		!validOpenMausBotThreadID(expected.ExecutionID) {
		return empty, "", errCoordinationUnavailable
	}
	current, err := a.runtime.CoordinationExecution(ctx, ownerID, expected.ExecutionID, "")
	if err != nil || subtle.ConstantTimeCompare([]byte(current.TokenDigest), []byte(hex.EncodeToString(digest[:]))) != 1 {
		return empty, "", errCoordinationUnavailable
	}
	current.TokenDigest = ""
	if current != expected {
		return empty, "", errCoordinationUnavailable
	}
	root, err := a.root(ctx, ownerID, current)
	if err != nil {
		return empty, "", err
	}
	return root, id, nil
}
