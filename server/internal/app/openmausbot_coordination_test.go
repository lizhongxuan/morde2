package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

type coordinationStoreStub struct {
	*openMausBotCapabilityStoreStub
	execution OpenMausBotCoordinationExecution
	saved     OpenMausBotCoordinationExecution
	digest    string
}

func (s *coordinationStoreStub) CoordinationExecution(_ context.Context, _, _, bridge string) (OpenMausBotCoordinationExecution, error) {
	if bridge != "" && bridge != "local-bridge" {
		return OpenMausBotCoordinationExecution{}, errCoordinationUnavailable
	}
	return s.execution, nil
}

func (s *coordinationStoreStub) CoordinationTargets(context.Context, OpenMausBotModelCapability, []byte) ([]string, error) {
	return nil, errCoordinationUnavailable
}

func (s *coordinationStoreStub) CreateCoordinationTurn(_ context.Context, _ OpenMausBotModelCapability, e OpenMausBotCoordinationExecution, digest []byte) error {
	if s.digest != "" {
		return errCoordinationUnavailable
	}
	s.saved, s.digest = e, hex.EncodeToString(digest)
	return nil
}

func (s *coordinationStoreStub) ReadCoordinationTurn(_ context.Context, digest []byte) (string, string, OpenMausBotCoordinationExecution, error) {
	if hex.EncodeToString(digest) != s.digest {
		return "", "", OpenMausBotCoordinationExecution{}, errCoordinationUnavailable
	}
	return "00000000-0000-4000-8000-000000000002", "u1234567", s.saved, nil
}

func TestOpenMausBotCoordinationRejectsUnboundRootAndStaleExecution(t *testing.T) {
	ctx := context.Background()
	store := &coordinationStoreStub{openMausBotCapabilityStoreStub: newOpenMausBotCapabilityStoreStub()}
	authority, err := NewOpenMausBotCoordinationAuthority(store, store)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	const bot = "bot_0123456789abcdef0123456789abcdef"
	sendID := "morde_" + strings.Repeat("a", 64)
	token, err := tokens.Issue(ctx, "u1234567", bot, bot, "c1234567", "thread_12345678", sendID)
	if err != nil {
		t.Fatal(err)
	}
	rootDigest := sha256.Sum256([]byte(token))
	e := OpenMausBotCoordinationExecution{
		RootDigest: hex.EncodeToString(rootDigest[:]), RootID: "root_1234", RootBotID: bot,
		RootThreadID: "thread_12345678", RootMessageID: "message_123", SendID: sendID,
		Kind: "child", NodeID: "child_5678", BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ThreadID: "thread_5678", ExecutionID: "execution_5678",
	}
	store.execution = e
	issue := func() (OpenMausBotCoordinationGrant, error) {
		return authority.Authorize(ctx, "u1234567", e.ExecutionID, "local-bridge")
	}
	if _, err := issue(); err == nil {
		t.Fatal("unbound send issued a delegation")
	}
	root, err := tokens.Bind(ctx, token, e.RootMessageID, e.RootID)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*OpenMausBotCoordinationExecution){
		"root bot":     func(row *OpenMausBotCoordinationExecution) { row.RootBotID = row.BotID },
		"message":      func(row *OpenMausBotCoordinationExecution) { row.RootMessageID = "message_456" },
		"send":         func(row *OpenMausBotCoordinationExecution) { row.SendID += "x" },
		"generation":   func(row *OpenMausBotCoordinationExecution) { row.RootID = "root_4321" },
		"conversation": func(row *OpenMausBotCoordinationExecution) { row.RootThreadID = row.ThreadID },
		"self":         func(row *OpenMausBotCoordinationExecution) { row.BotID = row.RootBotID },
		"wake":         func(row *OpenMausBotCoordinationExecution) { row.Kind = "wake" },
		"role":         func(row *OpenMausBotCoordinationExecution) { row.Kind = "root" },
	} {
		store.execution = e
		change(&store.execution)
		if _, err := issue(); err == nil {
			t.Fatalf("accepted mismatched %s", name)
		}
	}
	store.execution = e
	if _, err := authority.Authorize(ctx, "u7654321", e.ExecutionID, "local-bridge"); err == nil {
		t.Fatal("accepted a different owner")
	}
	if _, err := authority.Authorize(ctx, "u1234567", e.ExecutionID, "wrong-bridge"); err == nil {
		t.Fatal("accepted the wrong instance")
	}
	grant, err := issue()
	if err != nil || grant.Capability == token {
		t.Fatal("failed to issue a separate child authorization")
	}
	if _, _, err := authority.BindActive(ctx, grant.Capability); err == nil {
		t.Fatal("authorized a model request before the runtime accepted its capability")
	}
	store.execution.TokenDigest = store.digest
	if bound, _, err := authority.BindActive(ctx, grant.Capability); err != nil || bound != root {
		t.Fatal("lost the root turn attribution")
	}
	store.execution.NodeID = "replaced_5678"
	if _, _, err := authority.BindActive(ctx, grant.Capability); err == nil {
		t.Fatal("authorized a different child node")
	}
	store.execution.NodeID = e.NodeID
	if err := tokens.RevokeSend(ctx, root.OwnerID, root.BotID, root.ConversationID, root.SendID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := authority.BindActive(ctx, grant.Capability); err == nil {
		t.Fatal("the child retained a revoked parent authorization")
	}
}
