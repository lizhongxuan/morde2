package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func privateOpenMausBotDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && info.Mode().Perm()&0o077 == 0
}

// The process health cache is not an authorization cache. In particular, a
// surviving runtime can still accept its old capability after state replacement.
func (m *OpenMausBotManager) verifyInstance(key string, expected openMausBotInstanceState) error {
	root := filepath.Join(m.dataRoot, key)
	for _, dir := range []string{m.dataRoot, root, filepath.Join(root, "data"), filepath.Join(root, "home"), filepath.Join(m.dataRoot, "ports")} {
		if !privateOpenMausBotDirectory(dir) {
			return errors.New("OpenMausBot instance directory is unavailable or not private")
		}
	}
	actual, found, err := readOpenMausBotState(filepath.Join(root, "instance.json"))
	if err != nil || !found || actual != expected {
		return errors.New("OpenMausBot instance binding changed or is unavailable")
	}
	for _, port := range []int{expected.Port, expected.WebhookPort} {
		path := filepath.Join(m.dataRoot, "ports", strconv.Itoa(port)+".lock")
		if err := verifyOpenMausBotPortReservation(path, key); err != nil {
			return fmt.Errorf("verify OpenMausBot port reservation: %w", err)
		}
	}
	return nil
}

func verifyOpenMausBotPortReservation(path, key string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != int64(len(key)) {
		return errors.New("OpenMausBot port reservation is unavailable or invalid")
	}
	owner, err := os.ReadFile(path)
	if err != nil || string(owner) != key {
		return errOpenMausBotPortReserved
	}
	return nil
}

var errOpenMausBotPortReserved = errors.New("OpenMausBot port is reserved by another instance")

// Recheck even quiet streams. A blocked read would otherwise live until the
// runtime sent another frame, potentially long after the binding was revoked.
func (m *OpenMausBotManager) watchInstance(parent context.Context, key string, state openMausBotInstanceState, done <-chan struct{}) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		defer cancel()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				if m.verifyInstance(key, state) != nil {
					return
				}
			}
		}
	}()
	return ctx, cancel
}

// A complete reply may arrive before the periodic revocation check.
func (m *OpenMausBotManager) verifyResponse(ctx context.Context, key string, state openMausBotInstanceState, done <-chan struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return errors.New("OpenMausBot process exited during the request")
	default:
		return m.verifyInstance(key, state)
	}
}

func rejectOpenMausBotResponse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(openMausBotErrorBody))
}

type openMausBotBoundWriter struct {
	http.ResponseWriter
	verify   func() error
	rejected bool
}

// Preserve ResponseController support for streaming and upgrades.
func (w *openMausBotBoundWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *openMausBotBoundWriter) WriteHeader(status int) {
	if w.verify() != nil {
		w.rejected = true
		clear(w.Header())
		rejectOpenMausBotResponse(w.ResponseWriter)
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *openMausBotBoundWriter) Write(data []byte) (int, error) {
	if w.rejected {
		// A 503 was already sent. Returning a write error here would cause
		// ReverseProxy to abort that response before it reaches the client.
		return len(data), nil
	}
	if err := w.verify(); err != nil {
		return 0, err
	}
	return w.ResponseWriter.Write(data)
}

func (m *OpenMausBotManager) boundProxy(handler http.Handler, key string, state openMausBotInstanceState, done <-chan struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.verifyResponse(r.Context(), key, state, done) != nil {
			rejectOpenMausBotResponse(w)
			return
		}
		ctx, cancel := m.watchInstance(r.Context(), key, state, done)
		defer cancel()
		writer := &openMausBotBoundWriter{
			ResponseWriter: w,
			verify:         func() error { return m.verifyResponse(ctx, key, state, done) },
		}
		handler.ServeHTTP(writer, r.WithContext(ctx))
	})
}
