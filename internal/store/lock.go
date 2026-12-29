//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package store

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lockFiles waits until no other process is changing the data folder, and
// keeps others from doing so until unlock is called. The caller must hold s.mu
// and must not have the lock already: a second one would wait for the first,
// even within one process.
//
// The lock file stays when the lock is released, as deleting it would let two
// processes lock different files. If a process dies, the kernel releases its
// lock.
func (s *Store) lockFiles() (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(s.dir, lockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, &os.PathError{Op: "lock", Path: f.Name(), Err: err}
	}
	return func() { f.Close() }, nil // closing releases the lock
}
