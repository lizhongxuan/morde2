package runtimefiles

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path"
	"regexp"
	"unicode/utf8"

	"morde-runtime/contract"
	"morde-runtime/runtimecore"
)

var reportName = regexp.MustCompile(`^reports/[A-Za-z0-9_-]{1,64}\.md$`)

// BotArtifactHandler is deliberately excluded from Workspace.Handlers.
// Only a dedicated manager with a live authority can publish reports.
func (w *Workspace) BotArtifactHandler() runtimecore.ActionHandler {
	return &actionHandler{workspace: w, action: "create"}
}

func createBotReport(ctx context.Context, w *Workspace, root *os.Root, r contract.ExecuteRequest) (json.RawMessage, bool, error) {
	var a writeArguments
	if decodeUniqueArguments(r.Arguments, &a) != nil || !reportName.MatchString(a.Path) ||
		!utf8.ValidString(a.Content) || len(a.Content) == 0 || len(a.Content) > 40*1024 || r.WorkspaceDirectory == "" {
		return nil, false, ErrInvalidRequest
	}
	select {
	case w.writeGate <- struct{}{}:
		defer func() { <-w.writeGate }()
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	info, err := root.Lstat("reports")
	if err != nil || !info.IsDir() {
		return nil, false, ErrFileUnavailable
	}
	dir, err := root.OpenRoot("reports")
	if err != nil {
		return nil, false, ErrFileUnavailable
	}
	defer dir.Close()
	pinned, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, pinned) {
		return nil, false, ErrFileUnavailable
	}
	name := path.Base(a.Path)
	tmp := tempFilePrefix + rand.Text()
	var f *os.File
	err = runtimecore.WithBotPublication(ctx, r, func() error {
		var openErr error
		f, openErr = dir.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		return openErr
	})
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	defer dir.Remove(tmp)
	body := []byte(a.Content)
	if err = writeAllContext(ctx, f, body); err != nil {
		return nil, false, err
	}
	if f.Sync() != nil {
		return nil, false, ErrFileUnavailable
	}
	staged, err := f.Stat()
	if err != nil || !staged.Mode().IsRegular() || staged.Size() != int64(len(body)) {
		return nil, false, ErrFileUnavailable
	}
	// Link never replaces a pre-existing destination, including a dangling
	// symlink. A concurrent create loses cleanly instead of overwriting.
	err = runtimecore.WithBotPublication(ctx, r, func() error {
		parent, err := root.Lstat("reports")
		if err != nil || !os.SameFile(parent, pinned) {
			return ErrFileUnavailable
		}
		source, err := dir.Lstat(tmp)
		if err != nil || !os.SameFile(staged, source) {
			return ErrFileUnavailable
		}
		return dir.Link(tmp, name)
	})
	if err != nil {
		return nil, false, err
	}
	// From here onwards no error can prove a clean failure. Verify via the
	// pinned descriptor so replacing the path with a pipe cannot block us.
	if f.Chown(int(w.taskViewUID), int(w.taskViewGID)) != nil || f.Sync() != nil {
		return nil, true, runtimecore.ErrOperationUncertain
	}
	sum := sha256.Sum256(body)
	readback, err := io.ReadAll(io.NewSectionReader(f, 0, int64(len(body)+1)))
	if err != nil || sha256.Sum256(readback) != sum {
		return nil, true, runtimecore.ErrOperationUncertain
	}
	published, err := root.Lstat(a.Path)
	if err != nil || !os.SameFile(staged, published) || published.Size() != int64(len(body)) {
		return nil, true, runtimecore.ErrOperationUncertain
	}
	result, err := json.Marshal(struct {
		Path   string `json:"path"`
		Bytes  int    `json:"bytes_written"`
		SHA256 string `json:"sha256"`
	}{a.Path, len(body), hex.EncodeToString(sum[:])})
	return result, true, err
}
