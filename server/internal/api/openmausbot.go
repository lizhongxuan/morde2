package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/domain/identity"
)

// openMausBotProxy carries the authenticated request context used by the
// owner-scoped OpenMausBot event stream. It does not expose upstream routes.
type openMausBotProxy struct {
	verifier        botSessionVerifier
	revalidateEvery time.Duration
}

type botSessionVerifier interface {
	VerifySession(context.Context, string) (identity.Principal, error)
}

// OpenMausBotRuntimeManager is the per-user runtime lookup used by the
// OpenMausBot business service. Runtime traffic stays behind the internal
// gateway capability proxy and is not exposed as a public catch-all route.
type OpenMausBotRuntimeManager interface {
	HandlerForUser(userID string) (http.Handler, error)
}

// The upstream considers loopback an owner and cannot see Morde logout or
// revocation. Close long-lived streams when the original credential is revoked.
func (bot *openMausBotProxy) requestContext(c *gin.Context, principal identity.Principal) (context.Context, context.CancelFunc, bool) {
	ctx, cancel := context.WithCancel(c.Request.Context())
	if bot.verifier == nil { // Test fixtures may supply their own authorization.
		return ctx, cancel, true
	}
	var credential string
	if principal.Kind == identity.KindSession {
		cookie, err := c.Request.Cookie(portalCookieName)
		if err != nil {
			cancel()
			return nil, func() {}, false
		}
		credential = cookie.Value
	} else {
		parts := strings.Fields(c.GetHeader("Authorization"))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			cancel()
			return nil, func() {}, false
		}
		credential = parts[1]
	}
	interval := bot.revalidateEvery
	if interval <= 0 {
		interval = 5 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				var current identity.Principal
				var err error
				if principal.Kind == identity.KindSession {
					current, err = bot.verifier.VerifySession(ctx, credential)
				} else if verifier, ok := bot.verifier.(interface {
					VerifyClient(context.Context, string) (identity.Principal, error)
				}); ok {
					current, err = verifier.VerifyClient(ctx, credential)
					if len(current.Scopes) != 0 {
						err = identity.ErrInvalidCredential
					}
				} else {
					err = identity.ErrInvalidCredential
				}
				if err != nil || current.UserID != principal.UserID || current.MustChangePassword ||
					current.ClientInstallationID != principal.ClientInstallationID {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel, true
}

// New projects must not silently keep dispatching a message to the old DSH
// conversation worker when the visible assistant uses OpenMausBot.
func legacyBotMutationRoute(method, route string) bool {
	if method != http.MethodPost {
		return false
	}
	switch route {
	case "/api/conversations/:id/messages", "/api/projects/:id/conversations/:conversation_id/messages",
		"/api/conversations/:id/messages/:message_id/retry-processing",
		"/api/projects/:id/conversations/:conversation_id/messages/:message_id/retry-processing",
		"/api/conversations/:id/messages/:message_id/variants",
		"/api/projects/:id/conversations/:conversation_id/messages/:message_id/variants":
		return true
	default:
		return false
	}
}
