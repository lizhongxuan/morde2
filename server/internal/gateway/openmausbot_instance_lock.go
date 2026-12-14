//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package gateway

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// Lock the private owner directory, whose inode survives instance.json swaps.
// Do not inherit the lock into the long-running child.
func (m *OpenMausBotManager) lockInstanceStartup(key string) (func(), error) {
	if !privateOpenMausBotDirectory(m.dataRoot) {
		return nil, errors.New("OpenMausBot instance root is unavailable or not private")
	}
	root := filepath.Join(m.dataRoot, key)
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	unlock := func() { _ = unix.Close(fd) }
	deadline := time.Now().Add(m.startup)
	for {
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			var held, current unix.Stat_t
			if unix.Fstat(fd, &held) != nil || unix.Lstat(root, &current) != nil ||
				held.Dev != current.Dev || held.Ino != current.Ino || current.Mode&0o077 != 0 {
				unlock()
				return nil, errors.New("OpenMausBot owner directory is unavailable or not private")
			}
			return unlock, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) || time.Now().After(deadline) {
			unlock()
			return nil, errors.New("unable to lock OpenMausBot instance startup")
		}
		time.Sleep(openMausBotStartupPoll)
	}
}
