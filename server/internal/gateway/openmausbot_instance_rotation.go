package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func syncOpenMausBotDirectory(dir string) error {
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	return directory.Sync()
}

// Match the launcher's ownershipMarkerContents. The absolute path and role
// prevent either a cross-owner copy or a data/HOME swap from being adopted.
func openMausBotOwnerDigest(dir string, state openMausBotInstanceState) string {
	value := fmt.Sprintf("morde2-openmausbot-owner-v1\x00%s\x00%s\x00%s\x00%d\x00%d",
		filepath.Base(dir), dir, state.Capability, state.Port, state.WebhookPort)
	return fmt.Sprintf("%x\n", sha256.Sum256([]byte(value)))
}

const openMausBotOwnerFile = ".morde2-openmausbot-owner"

func openMausBotOwnerMarker(dir string) (string, error) {
	path := filepath.Join(dir, openMausBotOwnerFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		// A launcher that never reached initialization leaves an empty dir.
		if used, err := directoryHasEntries(dir); err == nil && !used {
			return "", nil
		}
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != 65 {
		return "", errors.New("OpenMausBot directory ownership marker is invalid")
	}
	value, err := os.ReadFile(path)
	return string(value), err
}

// Under the owner lock only a committed or journaled marker may be
// recovered. A running process must already own both directories.
func (m *OpenMausBotManager) rotationMarkers(key string, current openMausBotInstanceState, running bool) (map[string]string, error) {
	if err := m.verifyInstance(key, current); err != nil {
		return nil, err
	}
	root := filepath.Join(m.dataRoot, key)
	journal := filepath.Join(root, "instance.next")
	next, pending, err := readOpenMausBotState(journal)
	if err != nil {
		return nil, errors.New("invalid OpenMausBot rotation journal")
	}
	if pending && (next.Port != current.Port || next.WebhookPort != current.WebhookPort || next.Capability == current.Capability) {
		return nil, errors.New("OpenMausBot rotation journal does not match the instance")
	}
	markers := make(map[string]string)
	for _, role := range []string{"data", "home"} {
		dir := filepath.Join(root, role)
		marker, err := openMausBotOwnerMarker(dir)
		if err != nil {
			return nil, err
		}
		if (running || marker != "") && marker != openMausBotOwnerDigest(dir, current) && (!pending || marker != openMausBotOwnerDigest(dir, next)) {
			return nil, errors.New("OpenMausBot directory belongs to another instance")
		}
		markers[dir] = marker
	}
	if pending {
		// Revert interrupted marker writes before discarding the old journal.
		// Even a well-formed journal never supplies the next runtime credential.
		for dir, marker := range markers {
			if marker == openMausBotOwnerDigest(dir, next) {
				if err := installOpenMausBotFile(filepath.Join(dir, openMausBotOwnerFile), []byte(openMausBotOwnerDigest(dir, current)), true); err != nil {
					return nil, err
				}
			}
		}
		if err := os.Remove(journal); err != nil {
			return nil, err
		}
	}
	return markers, nil
}

func (m *OpenMausBotManager) rotateColdCapability(key string, current openMausBotInstanceState) (openMausBotInstanceState, error) {
	markers, err := m.rotationMarkers(key, current, false)
	if err != nil {
		return openMausBotInstanceState{}, err
	}
	return m.commitBridgeRotation(key, current, markers)
}

// Both cold and live rotations commit under the startup lock. The journal
// must never authenticate a connection before both markers have been synced.
func (m *OpenMausBotManager) commitBridgeRotation(key string, current openMausBotInstanceState, markers map[string]string) (openMausBotInstanceState, error) {
	var empty openMausBotInstanceState
	root := filepath.Join(m.dataRoot, key)
	journal := filepath.Join(root, "instance.next")
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return empty, err
	}
	next := current
	next.Capability = base64.RawURLEncoding.EncodeToString(token)
	if err := writeOpenMausBotState(journal, next); err != nil {
		return empty, err
	}
	for dir, marker := range markers {
		if err := installOpenMausBotFile(filepath.Join(dir, openMausBotOwnerFile), []byte(openMausBotOwnerDigest(dir, next)), marker != ""); err != nil {
			return empty, err
		}
	}
	if err := m.verifyInstance(key, current); err != nil {
		return empty, err
	}
	if err := os.Rename(journal, filepath.Join(root, "instance.json")); err != nil {
		return empty, err
	}
	if err := syncOpenMausBotDirectory(root); err != nil {
		return empty, err
	}
	if err := m.verifyInstance(key, next); err != nil {
		return empty, err
	}
	return next, nil
}
