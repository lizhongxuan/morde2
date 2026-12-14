package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
)

func TestManagedOpenMausBotCoordination(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{coordination: &coordinationModel{}, hasTools: true})
}

func TestManagedOpenMausBotCoordinationTwoCollaborators(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{coordination: &coordinationModel{two: true}, hasTools: true})
}

func TestManagedOpenMausBotCoordinationRevocation(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{coordination: &coordinationModel{revoke: true}, hasTools: true})
}

func TestManagedOpenMausBotCoordinationArchive(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{coordination: &coordinationModel{archive: true}, hasTools: true})
}

func TestManagedOpenMausBotCoordinationBudget(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{coordination: &coordinationModel{limit: make(chan int, 1)}, hasTools: true})
}

func (s *managedModelExecutionVerifier) CoordinationExecution(ctx context.Context, ownerID, executionID, bridge string) (app.OpenMausBotCoordinationExecution, error) {
	manager := s.manager.Load()
	if manager == nil {
		return app.OpenMausBotCoordinationExecution{}, errors.New("runtime unavailable")
	}
	return manager.CoordinationExecution(ctx, ownerID, executionID, bridge)
}

type coordinationModel struct {
	root, child, wake atomic.Int32
	reports           atomic.Uint32
	two               bool
	revoke, archive   bool
	limit             chan int
	started, release  chan struct{}
}

func (m *coordinationModel) complete(request app.ModelRequest) (app.ModelResponse, error) {
	usage := app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}
	for _, tool := range request.Tools {
		if strings.Contains(tool.Name, "coordinate_bots") {
			if m.root.Add(1) == 1 {
				return app.ModelResponse{ToolCalls: []app.ModelToolCall{{CallID: "synthetic-coordination", Name: tool.Name,
					Arguments: "{}"}}, StopReason: "tool_calls", Usage: usage}, nil
			}
			return app.ModelResponse{Text: "Delegation started", StopReason: "stop", Usage: usage}, nil
		}
	}
	receivedMessage := false
	var reports uint32
	for _, item := range request.Input {
		for _, part := range item.Parts {
			if strings.Contains(part.Text, "ContributorReport42") {
				reports |= 1
			}
			if strings.Contains(part.Text, "ContributorReport43") {
				reports |= 2
			}
			receivedMessage = receivedMessage || strings.Contains(part.Text, "independent analysis of the number 42")
		}
	}
	if reports != 0 {
		m.wake.Add(1)
		m.reports.Or(reports)
		if m.two && m.reports.Load() != 3 {
			return app.ModelResponse{Text: "Waiting for the other report", StopReason: "stop", Usage: usage}, nil
		}
		return app.ModelResponse{Text: "CoordinatorReceived42", StopReason: "stop", Usage: usage}, nil
	}
	if !receivedMessage {
		return app.ModelResponse{}, errors.New("the child did not receive the user's delegated message")
	}
	if m.started != nil {
		m.started <- struct{}{}
		select {
		case <-m.release:
		case <-time.After(30 * time.Second):
			return app.ModelResponse{}, errors.New("timed out waiting for coordination revocation")
		}
	}
	if m.child.Add(1) == 2 {
		return app.ModelResponse{Text: "ContributorReport43", StopReason: "stop", Usage: usage}, nil
	}
	return app.ModelResponse{Text: "ContributorReport42", StopReason: "stop", Usage: usage}, nil
}

func runManagedCoordination(t *testing.T, ctx context.Context, service *app.OpenMausBotService, manager *OpenMausBotManager,
	model *postgresSyntheticModel, principal identity.Principal, bot app.OpenMausBot, conversation app.OpenMausBotConversation, modelErrors chan int) {
	t.Helper()
	service.SetDelegationWriteEnabled(true)
	peer, _, err := service.Create(ctx, principal, app.CreateOpenMausBotCommand{Name: "Contributor", IdempotencyKey: "real-db-bot-peer-1"})
	if err != nil {
		t.Fatal(err)
	}
	participants := []string{peer.ID}
	if model.coord.two {
		second, _, err := service.Create(ctx, principal, app.CreateOpenMausBotCommand{Name: "Reviewer", IdempotencyKey: "real-db-bot-peer-2"})
		if err != nil {
			t.Fatal(err)
		}
		participants = append(participants, second.ID)
	}
	_, err = service.PatchConversationPreferences(ctx, principal, app.PatchOpenMausBotPreferencesCommand{
		BotID: bot.ID, ConversationID: conversation.ID, ParticipantBotIDs: participants})
	if err != nil {
		t.Fatal(err)
	}
	sendCtx, disconnect := context.WithCancel(ctx)
	delivery, _, err := service.SendConversationMessage(sendCtx, principal, app.SendOpenMausBotMessageCommand{
		BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "real_db_coord_message_1",
		IdempotencyKey: "real-db-coord-message-key-1", Text: "Provide an independent analysis of the number 42.", DelegatedBotIDs: participants})
	disconnect()
	if err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if model.coord.limit != nil {
		select {
		case status := <-model.coord.limit:
			if status != http.StatusTooManyRequests {
				t.Fatalf("expected quota rejection, got %d", status)
			}
		case <-wait.Done():
			t.Fatal("child did not check the current account budget")
		}
		var grants, calls int
		err := model.pool.QueryRow(ctx, `SELECT count(a.id),count(l.call_id)
FROM openmausbot_coordination_turns a LEFT JOIN model_call_ledger l ON l.openmausbot_coordination_turn_id=a.id
WHERE a.owner_id=$1 AND a.kind='child'`, principal.UserID).Scan(&grants, &calls)
		if err != nil || grants != 1 || calls != 0 || model.coord.child.Load() != 0 {
			t.Fatalf("over-budget child grants=%d ledger=%d: %v", grants, calls, err)
		}
		return
	}
	if model.coord.two {
		for range participants {
			select {
			case <-model.coord.started:
			case <-wait.Done():
				close(model.coord.release)
				t.Fatal("collaborators did not run concurrently")
			}
		}
		page, err := service.ListDelegatedTasks(wait, principal, bot.ID, conversation.ID)
		close(model.coord.release)
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("missing concurrent collaborators after reconnect: %v", err)
		}
		for _, task := range page.Items {
			if task.State != app.OpenMausBotDelegationWorking || !task.StatusConsistent || !task.DetailsAvailable {
				t.Fatalf("concurrent collaborator state=%s consistent=%v details=%v", task.State, task.StatusConsistent, task.DetailsAvailable)
			}
		}
		t.Log("two child model requests active concurrently after sender disconnect")
	} else if model.coord.started != nil {
		select {
		case <-model.coord.started:
		case <-wait.Done():
			t.Fatal("child did not reach model dispatch")
		}
		remove := app.PatchOpenMausBotPreferencesCommand{BotID: bot.ID, ConversationID: conversation.ID}
		restore := remove
		if model.coord.archive {
			archived, unmarked := app.OpenMausBotConversationArchived, app.OpenMausBotConversationUnmarked
			remove.Mark, restore.Mark = &archived, &unmarked
		} else {
			remove.ParticipantBotIDs, restore.ParticipantBotIDs = []string{}, participants
		}
		// Restoring the roster or unarchiving cannot reinstate a withdrawn grant.
		if _, err = service.PatchConversationPreferences(ctx, principal, remove); err == nil {
			_, err = service.PatchConversationPreferences(ctx, principal, restore)
		}
		close(model.coord.release)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case status := <-modelErrors:
			if status != http.StatusUnauthorized {
				t.Fatalf("unexpected status after removing collaborator: %d", status)
			}
		case <-wait.Done():
			t.Fatal("revoked child returned an unchecked result")
		}
		if model.coord.wake.Load() != 0 {
			t.Fatal("revocation permitted an unauthorized wake")
		}
		return
	}
	replyErr := waitForManagedOpenMausBotReply(wait, manager, principal.UserID, bot.RuntimeID, conversation.RuntimeID, "CoordinatorReceived42")
	var child, wake, turns, roots, charged int
	if err := model.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE a.kind='child' AND a.bot_id=ANY($2::text[])),
 count(*) FILTER(WHERE a.kind='wake' AND a.bot_id=$3), count(DISTINCT a.execution_id),count(DISTINCT t.id),
 count(*) FILTER(WHERE l.state='settled' AND l.input_tokens=3 AND l.output_tokens=4)
FROM openmausbot_model_turns t
JOIN model_call_ledger l ON l.openmausbot_turn_id=t.id AND l.owner_id=t.owner_id
LEFT JOIN openmausbot_coordination_turns a ON a.id=l.openmausbot_coordination_turn_id
WHERE t.send_id=$1`, delivery.SendID, participants, bot.ID).Scan(&child, &wake, &turns, &roots, &charged); err != nil {
		t.Fatal(err)
	}
	var status int
	select {
	case status = <-modelErrors:
	default:
	}
	t.Logf("calls root=%d child=%d wake=%d gateway error status=%d ledger child=%d wake=%d generations=%d roots=%d settled=%d",
		model.coord.root.Load(), model.coord.child.Load(), model.coord.wake.Load(), status, child, wake, turns, roots, charged)
	if replyErr != nil || status != 0 || child != len(participants) || wake < 1 || wake > len(participants) || turns != child+wake || roots != 1 || charged != child+wake+2 {
		t.Fatalf("delegation did not return a verified result to its original conversation: %v", replyErr)
	}
	page, err := service.ListDelegatedTasks(ctx, principal, bot.ID, conversation.ID)
	if err != nil || len(page.Items) != len(participants) {
		t.Fatalf("unexpected delegated task count %d: %v", len(page.Items), err)
	}
	seen := make(map[string]bool)
	for _, task := range page.Items {
		t.Logf("task state=%s consistent=%v details=%v report=%v", task.State, task.StatusConsistent, task.DetailsAvailable, task.ResultReport != "")
		if task.State != app.OpenMausBotDelegationDone || !task.DetailsAvailable ||
			!task.StatusConsistent || !strings.Contains(task.ResultReport, "ContributorReport4") {
			t.Fatal("delegation receipts did not match the selected collaborator")
		}
		seen[task.CollaboratorBotID] = true
	}
	for _, id := range participants {
		if !seen[id] {
			t.Fatal("a selected collaborator was missing")
		}
	}
}
