package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"morde/server/internal/app"
)

func TestOpenMausBotRoutineExecutionRejectsStaleBridgeAndOtherThreads(t *testing.T) {
	ctx := context.Background()
	scope := app.OpenMausBotRoutineScope{OwnerID: openMausBotMessageTestOwner, RuntimeBotID: openMausBotMessageTestBot,
		RoutineID: "routine-01", RunID: "run-01", ThreadID: openMausBotMessageTestThread}
	digest := sha256.Sum256([]byte("test-only"))
	const bridge = "morde_test_message_capability_0123456789abcdef"
	for _, phase := range []string{"working", "authorizing"} {
		t.Run(phase, func(t *testing.T) {
			manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != routineExecutionPath+scope.RunID || r.Header.Get(OpenMausBotCapabilityHeader) != bridge {
					t.Error("unexpected execution request")
				}
				row := routineExecutionSnapshot{BotID: scope.RuntimeBotID, RoutineID: scope.RoutineID, ThreadID: scope.ThreadID, RunID: scope.RunID, Phase: phase}
				if phase == "working" {
					row.ExecutionID = "execution-1234"
					row.TokenDigest = hex.EncodeToString(digest[:])
				}
				if err := json.NewEncoder(w).Encode(row); err != nil {
					t.Error(err)
				}
			}))
			for _, test := range []struct {
				target app.OpenMausBotRoutineScope
				match  bool
			}{
				{target: scope, match: true},
				{target: app.OpenMausBotRoutineScope{OwnerID: scope.OwnerID, RuntimeBotID: scope.RuntimeBotID,
					RoutineID: scope.RoutineID, RunID: scope.RunID, ThreadID: "thread_other"}},
			} {
				if err := manager.CheckRoutineAdmission(ctx, test.target, bridge); (err == nil) != (test.match && phase == "authorizing") {
					t.Fatalf("wrong admission decision: %v", err)
				}
				if _, err := manager.ActiveRoutineExecution(ctx, test.target, digest); (err == nil) != (test.match && phase == "working") {
					t.Fatalf("wrong execution decision: %v", err)
				}
			}
			if err := manager.CheckRoutineAdmission(ctx, scope, bridge+"x"); err == nil {
				t.Fatal("stale bridge accepted")
			}
			if _, err := manager.ActiveRoutineExecution(ctx, scope, [32]byte{}); err == nil {
				t.Fatal("mismatched bearer accepted")
			}
		})
	}
}

func TestOpenMausBotRoutineRecoveryRequiresPrivateRegistration(t *testing.T) {
	manager, _ := newOpenMausBotMessageTestManager(t, http.NotFoundHandler())
	ctx := context.Background()
	if resumed, err := manager.ResumeRegisteredRoutines(ctx, openMausBotMessageTestOwner, openMausBotMessageTestBot); resumed || err != nil {
		t.Fatalf("unregistered owner resumed: %t %v", resumed, err)
	}
	path := manager.routineMarker(openMausBotMessageTestOwner, openMausBotMessageTestBot)
	if err := os.Symlink("missing", path); err != nil {
		t.Fatal(err)
	}
	if resumed, err := manager.ResumeRegisteredRoutines(ctx, openMausBotMessageTestOwner, openMausBotMessageTestBot); resumed || err == nil {
		t.Fatal("symbolic link was accepted as a routine marker")
	}
}
