package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Backup is backup.json: where backups go, and how the last one went.
type Backup struct {
	Repo string `json:"repo"` // owner/name on GitHub
	Key  string `json:"key"`  // private deploy key
	Auto bool   `json:"auto"` // repeat every day

	LastTry   time.Time `json:"last_try"`
	LastOK    time.Time `json:"last_ok"`
	LastError string    `json:"last_error,omitempty"`
	Commit    string    `json:"commit,omitempty"`
}

func (s *Store) backupPath() string { return filepath.Join(s.dir, "backup.json") }

func (s *Store) loadBackup() (*Backup, error) {
	b := &Backup{}
	err := readJSON(s.backupPath(), b)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// Backup returns the backup settings for Remy's own use, or nil if there are
// none.
func (s *Store) Backup() (b *Backup, err error) {
	err = s.read(func() error {
		b, err = s.loadBackup()
		return err
	})
	return b, err
}

// AdminBackup returns the backup settings to the admin, or nil.
func (s *Store) AdminBackup(u *User) (b *Backup, err error) {
	err = s.admin(u, func(*accounts) error {
		b, err = s.loadBackup()
		return err
	})
	return b, err
}

func (s *Store) SaveBackup(u *User, b Backup) error {
	return s.admin(u, func(*accounts) error { return writeJSON(s.backupPath(), b) })
}

// DeleteBackup stops backups and forgets the key.
func (s *Store) DeleteBackup(u *User) error {
	return s.admin(u, func(*accounts) error {
		if err := os.Remove(s.backupPath()); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

// RecordBackup notes how a backup with the settings b went, unless they have
// been changed since it started.
func (s *Store) RecordBackup(b Backup, commit, problem string) error {
	return s.write(func() error {
		now, err := s.loadBackup()
		if err != nil || now == nil || now.Repo != b.Repo || now.Key != b.Key {
			return err
		}
		now.LastTry, now.LastError = time.Now().UTC().Truncate(time.Second), problem
		if problem == "" {
			now.LastOK, now.Commit = now.LastTry, commit
		}
		return writeJSON(s.backupPath(), now)
	})
}

// BackupFiles reads everything worth backing up, all as of the same moment,
// keyed by "box/file". Thumbnails are left out: the full photo stands in for a
// missing one. It uses write, though it changes nothing, so that another
// process can't move or delete recipes halfway through.
func (s *Store) BackupFiles() (map[string][]byte, error) {
	out := map[string][]byte{}
	err := s.write(func() error {
		for id := range s.boxes {
			files, err := os.ReadDir(s.boxPath(id))
			if err != nil {
				return err
			}
			for _, f := range files {
				name := f.Name()
				if !f.Type().IsRegular() || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".thumb.jpg") {
					continue
				}
				if out[id+"/"+name], err = os.ReadFile(filepath.Join(s.boxPath(id), name)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return out, err
}
