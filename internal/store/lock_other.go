//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd)

package store

// lockFiles does nothing here, as the standard library has no flock for this
// system. Two Remy processes must not use the same data folder on it, not even
// briefly.
func (s *Store) lockFiles() (unlock func(), err error) { return func() {}, nil }
