package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type timelineServiceStub struct {
	openMausBotTaskFeedAPIServiceStub
	calls int
	err   error
}

func (s *timelineServiceStub) TaskTimeline(_ context.Context, principal identity.Principal, botID, taskID string) (app.OpenMausBotTaskTimeline, error) {
	s.calls++
	if principal.UserID != "u1234567" || taskID != botID+":wire_task:thread_01" {
		return app.OpenMausBotTaskTimeline{}, domain.NewError(domain.CodeForbidden, "no access")
	}
	return app.OpenMausBotTaskTimeline{Linked: true}, s.err
}

func TestOpenMausBotTaskTimelineRoute(t *testing.T) {
	service := &timelineServiceStub{}
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	const bot = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const path = "/api/bot-tasks/timeline?bot_id=" + bot + "&task_id=" + bot + "%3Awire_task%3Athread_01"
	check := func(p *identity.Principal, target string, want int) {
		t.Helper()
		router := newOpenMausBotTaskFeedAPITestRouter(t, service, p)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("status=%d body=%s", w.Code, w.Body)
		}
		if want == 200 {
			if !strings.Contains(w.Body.String(), `"items":[]`) || !strings.Contains(w.Body.String(), `"linked":true`) {
				t.Fatal(w.Body.String())
			}
		} else if !strings.Contains(w.Body.String(), `"error"`) {
			t.Fatal(w.Body.String())
		}
	}
	check(nil, path, 401)
	for _, bad := range []string{path + "&thread_id=other", path + "&task_id=other", path + "&bot_id=" + bot, path + "%ff", "/api/bot-tasks/timeline?bot_id=" + bot} {
		check(&principal, bad, 400)
	}
	if service.calls != 0 {
		t.Fatal("unexpected timeline call")
	}
	check(&principal, path, 200)
	check(&principal, path+"x", 403)
	service.err = domain.NewError(domain.CodeNotFound, "task unavailable")
	check(&principal, path, 404)
	service.err = domain.NewError(domain.CodeConflict, "task changed")
	check(&principal, path, 409)
	service.err = domain.NewError(domain.CodeHostNotReady, "runtime unavailable")
	check(&principal, path, 503)
}
