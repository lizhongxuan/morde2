package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"morde/server/internal/domain"
)

func TestListOpenMausBotPendingRequestsUsesOwnerScopedInboxAllowlist(t *testing.T) {
	const otherBot = "bot_abcdef0123456789abcdef0123456789"
	const ownBot = openMausBotMessageTestBot
	owner := openMausBotMessageTestOwner
	now := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/inbox" || r.Header.Get(OpenMausBotCapabilityHeader) == "" {
			t.Fatalf("inbox request = %s %s, capability=%t", r.Method, r.URL.String(), r.Header.Get(OpenMausBotCapabilityHeader) != "")
		}
		query := r.URL.Query()
		if query.Get("projection") != "pending-requests" || query.Get("limit") != "2" || query.Get("cursor") != "signed.cursor" ||
			len(query["bot_id"]) != 2 || query["bot_id"][0] != ownBot || query["bot_id"][1] != otherBot {
			t.Fatalf("inbox query = %v", query)
		}
		writeOpenMausBotJSON(w, http.StatusOK, `{"items":[{"botId":"`+ownBot+`","threadId":"thread_12345678","requestId":"request_1234","messageId":"message_1234","kind":"permission","title":"Read project?","summary":"Review files","tool":"read_file","options":["Allow","Deny"],"createdAt":`+
			fmt.Sprint(now.UnixMilli())+`}],"pending_count":1,"next_cursor":"","has_more":false,"as_of":`+fmt.Sprint(now.UnixMilli())+`,"rawCard":{"secret":"hidden"}}`)
	}))
	page, err := manager.ListOpenMausBotPendingRequests(context.Background(), owner, []string{otherBot, ownBot}, 2, "signed.cursor")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].BotID != ownBot || page.Items[0].ThreadID != "thread_12345678" ||
		page.Items[0].RequestID != "request_1234" || page.Items[0].Kind != "permission" || len(page.Items[0].Options) != 2 ||
		!page.Items[0].CreatedAt.Equal(now) || !page.AsOf.Equal(now) || page.PendingCount != 1 || page.HasMore || page.NextCursor != "" {
		t.Fatalf("pending request page = %+v", page)
	}
}

func TestListOpenMausBotPendingRequestsRejectsUnexpectedRuntimeIdentityAndErrors(t *testing.T) {
	t.Run("runtime Bot outside allowlist", func(t *testing.T) {
		manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeOpenMausBotJSON(w, http.StatusOK, `{"items":[{"botId":"bot_abcdef0123456789abcdef0123456789","threadId":"thread_12345678","requestId":"request_1234","messageId":"message_1234","kind":"question","title":"Choose","summary":"","options":[],"createdAt":1797123723000}],"pending_count":1,"next_cursor":"","has_more":false,"as_of":1797123723000}`)
		}))
		_, err := manager.ListOpenMausBotPendingRequests(context.Background(), openMausBotMessageTestOwner, []string{openMausBotMessageTestBot}, 20, "")
		if err == nil {
			t.Fatal("runtime item outside allowlist was accepted")
		}
	})
	t.Run("upstream bad request remains error", func(t *testing.T) {
		manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		}))
		_, err := manager.ListOpenMausBotPendingRequests(context.Background(), openMausBotMessageTestOwner, []string{openMausBotMessageTestBot}, 20, "bad.cursor")
		if domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatalf("upstream rejection error = %v", err)
		}
	})
}

func TestOpenMausBotInboxPathAllowlistIsNarrow(t *testing.T) {
	valid := url.Values{"projection": {"pending-requests"}, "bot_id": {openMausBotMessageTestBot}, "limit": {"20"}}
	if !validOpenMausBotClientPath("/api/inbox?"+valid.Encode()) || !validOpenMausBotClientMethod(http.MethodGet, "/api/inbox?"+valid.Encode()) {
		t.Fatal("valid owner-filtered pending request route was rejected")
	}
	for _, path := range []string{
		"/api/inbox?projection=other&bot_id=" + openMausBotMessageTestBot + "&limit=20",
		"/api/inbox?projection=pending-requests&bot_id=" + openMausBotMessageTestBot + "&limit=20&raw=1",
		"/api/inbox?projection=pending-requests&bot_id=other&limit=20",
		"/api/inbox?projection=pending-requests&bot_id=" + openMausBotMessageTestBot + "&limit=51",
	} {
		if validOpenMausBotClientPath(path) {
			t.Errorf("unexpected inbox path was allowed: %s", path)
		}
	}
	if validOpenMausBotClientMethod(http.MethodPost, "/api/inbox?"+valid.Encode()) {
		t.Fatal("write method was allowed on the pending request route")
	}
}
