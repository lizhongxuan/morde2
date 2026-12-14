package gateway

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"morde/server/internal/domain"
)

// An empty marker only identifies owners whose runtime needs to resume after
// a cold start. It contains no schedule data, execution status or authority.
func (m *OpenMausBotManager) routineMarker(ownerID, botID string) string {
	return filepath.Join(m.dataRoot, openMausBotUserKey(ownerID), "routine-"+botID+".registered")
}

func (m *OpenMausBotManager) registerRoutine(ownerID, botID string) error {
	if _, _, err := m.stateForUser(ownerID); err != nil {
		return err
	}
	path := m.routineMarker(ownerID, botID)
	if err := installOpenMausBotFile(path, nil, false); !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkRoutineMarker(path)
}

func checkRoutineMarker(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != 0 {
		return errors.New("invalid routine registration")
	}
	return nil
}

// ResumeRegisteredRoutines runs only for an active Bot and approved owner
// claimed by the scanner. The usual manager verifies ownership and serializes
// attachment/startup. Only the runtime decides which occurrences are due.
func (m *OpenMausBotManager) ResumeRegisteredRoutines(ctx context.Context, ownerID, botID string) (bool, error) {
	if m == nil || !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) {
		return false, errors.New("invalid routine registration identity")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	key := openMausBotUserKey(ownerID)
	root := filepath.Join(m.dataRoot, key)
	if !privateOpenMausBotDirectory(m.dataRoot) || !privateOpenMausBotDirectory(root) {
		return false, nil
	}
	if err := checkRoutineMarker(m.routineMarker(ownerID, botID)); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	state, found, err := readOpenMausBotState(filepath.Join(root, "instance.json"))
	if err != nil || !found || m.verifyInstance(key, state) != nil {
		return false, errors.New("routine owner instance unavailable")
	}
	if _, err := m.HandlerForUser(ownerID); err != nil {
		return false, fmt.Errorf("resume registered routine owner: %w", err)
	}
	return true, nil
}
