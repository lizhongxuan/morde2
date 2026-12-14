package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"morde/server/internal/domain"
)

// RotateBridgeCapability changes the credential of an attached process without
// starting a new one. The caller is the local process supervisor, never a
// user-facing request. A failed acknowledgement does not restore the old key.
func (m *OpenMausBotManager) RotateBridgeCapability(userID string) error {
	if m == nil || !domain.ValidUserID(userID) {
		return domain.InvalidArgument("user_id", "user id is invalid")
	}
	key := openMausBotUserKey(userID)
	m.mu.Lock()
	instance := m.instances[key]
	m.mu.Unlock()
	if instance == nil {
		return errors.New("OpenMausBot runtime is not attached")
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.handler == nil {
		return errors.New("OpenMausBot runtime is detached")
	}
	select {
	case <-instance.done:
		return errors.New("OpenMausBot runtime has stopped")
	default:
	}
	unlock, err := m.lockInstanceStartup(key)
	if err != nil {
		return err
	}
	defer unlock()
	current := instance.state
	markers, err := m.rotationMarkers(key, current, true)
	if err != nil {
		return err
	}
	if err := m.checkBridgeRotation(current); err != nil {
		return err
	}
	next, err := m.commitBridgeRotation(key, current, markers)
	if err != nil {
		return err
	}
	return m.attachRotatedBridge(key, instance, next)
}

func (m *OpenMausBotManager) checkBridgeRotation(state openMausBotInstanceState) error {
	request, err := http.NewRequest(http.MethodGet, openMausBotAddress(state.Port)+"/api/morde/model-catalog", nil)
	if err != nil {
		return err
	}
	request.Header.Set(OpenMausBotCapabilityHeader, state.Capability)
	response, err := m.client.Do(request)
	if err != nil {
		return errors.New("OpenMausBot bridge rotation probe failed")
	}
	defer func() { _ = response.Body.Close() }()
	var version struct {
		Catalog  int `json:"catalog_version"`
		Rotation int `json:"bridge_rotation_version"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&version) != nil ||
		version.Catalog != 2 || version.Rotation != 1 {
		return errors.New("OpenMausBot runtime does not support live bridge rotation")
	}
	return nil
}

// Called with instance.mu held. A second Portal may have rotated this process.
// Never attach to a moved listener or silently upgrade a previously issued proxy.
func (m *OpenMausBotManager) refreshBridgeBinding(key string, instance *openMausBotManagedInstance) error {
	if err := m.verifyInstance(key, instance.state); err == nil || !privateOpenMausBotDirectory(filepath.Join(m.dataRoot, key)) {
		return err
	}
	unlock, err := m.lockInstanceStartup(key)
	if err != nil {
		return err
	}
	defer unlock()
	next, found, err := readOpenMausBotState(filepath.Join(m.dataRoot, key, "instance.json"))
	if err != nil || !found || next.Capability == instance.state.Capability ||
		next.Port != instance.state.Port || next.WebhookPort != instance.state.WebhookPort {
		return errors.New("OpenMausBot instance binding changed or is unavailable")
	}
	if _, err := m.rotationMarkers(key, next, true); err != nil {
		return err
	}
	return m.attachRotatedBridge(key, instance, next)
}

func (m *OpenMausBotManager) attachRotatedBridge(key string, instance *openMausBotManagedInstance, next openMausBotInstanceState) error {
	if err := m.checkBridgeRotation(next); err != nil {
		return err
	}
	if err := m.verifyInstance(key, next); err != nil {
		return err
	}
	proxy, err := NewOpenMausBotProxy(openMausBotAddress(next.Port), next.Capability)
	if err != nil {
		return err
	}
	instance.handler = m.boundProxy(proxy, key, next, instance.done)
	instance.state, instance.checked = next, time.Now()
	instance.modelCatalogReady = false
	return nil
}
