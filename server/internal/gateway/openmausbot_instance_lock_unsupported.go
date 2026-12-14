//go:build !darwin && !linux && !freebsd && !openbsd && !netbsd && !dragonfly

package gateway

import "errors"

func (m *OpenMausBotManager) lockInstanceStartup(key string) (func(), error) {
	return nil, errors.New("OpenMausBot instance locking is unavailable on this platform")
}
