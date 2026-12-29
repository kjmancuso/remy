package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"remy/internal/backup"
	"remy/internal/store"
)

const (
	backupEvery   = 24 * time.Hour
	backupRetry   = time.Hour
	backupTimeout = 3 * time.Minute
)

var errBusy = backup.Problem("A backup is already running.")

// RunBackups makes the daily backups until ctx ends.
func (s *Server) RunBackups(ctx context.Context) {
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		b, err := s.store.Backup()
		if err != nil {
			s.log.Error("backup settings can't be read", "err", err)
			continue
		}
		if !backupDue(b, time.Now()) {
			continue
		}
		_, _ = s.backUp(ctx, *b, false) // it logs how it went
	}
}

// backupDue waits for a first backup made by hand, which shows that the key has
// been added on GitHub.
func backupDue(b *store.Backup, now time.Time) bool {
	return b != nil && b.Auto && !b.LastOK.IsZero() && now.Sub(b.LastOK) >= backupEvery && now.Sub(b.LastTry) >= backupRetry
}

func (s *Server) backUp(ctx context.Context, b store.Backup, allowShrink bool) (backup.Result, error) {
	if !s.backingUp.TryLock() {
		return backup.Result{}, errBusy
	}
	defer s.backingUp.Unlock()
	ctx, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()
	start := time.Now()
	s.log.Info("backup started", "repo", b.Repo)
	var res backup.Result
	files, err := s.store.BackupFiles()
	if err == nil {
		res, err = s.backups.Run(ctx, b.Repo, b.Key, files, allowShrink)
	}
	took := time.Since(start).Milliseconds()
	problem := ""
	if err == nil {
		s.log.Info("backup finished", "repo", b.Repo, "files", len(files), "changed", res.Changed, "commit", res.Commit, "ms", took)
	} else {
		s.log.Error("backup failed", "repo", b.Repo, "err", err, "ms", took)
		var p backup.Problem
		if problem = "Something went wrong. The details are in the server's log."; errors.As(err, &p) {
			problem = string(p)
		}
	}
	return res, errors.Join(err, s.store.RecordBackup(b, res.Commit, problem))
}

func (s *Server) backupPage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	b, err := s.store.AdminBackup(u)
	if err != nil {
		return err
	}
	data := map[string]any{"B": b}
	if b != nil {
		if data["Public"], err = backup.PublicKey(b.Key); err != nil {
			data["Public"] = ""
		}
		data["Shrink"] = b.LastError == backup.ErrShrink.Error()
	}
	return s.show(w, r, u, "backup", "Backups", data)
}

func (s *Server) saveBackup(w http.ResponseWriter, r *http.Request, u *store.User) error {
	old, err := s.store.AdminBackup(u)
	if err != nil {
		return err
	}
	b := store.Backup{Auto: r.FormValue("auto") != ""}
	if b.Repo, err = backup.ParseRepo(r.FormValue("repo")); err != nil {
		return store.Invalid(err.Error())
	}
	msg := "Saved."
	switch pasted := r.FormValue("key"); {
	case pasted != "":
		if b.Key, err = backup.CleanKey(pasted); err != nil {
			return store.Invalid(err.Error())
		}
	case old != nil && old.Repo == b.Repo && r.FormValue("new_key") == "":
		b.Key = old.Key
	default: // GitHub accepts a deploy key on only one repository
		if b.Key, err = backup.NewKey(); err != nil {
			return err
		}
		msg = "Saved, with a new key. Add it on GitHub before backing up."
	}
	if old != nil && old.Repo == b.Repo && old.Key == b.Key {
		b.LastTry, b.LastOK, b.LastError, b.Commit = old.LastTry, old.LastOK, old.LastError, old.Commit
	}
	if err := s.store.SaveBackup(u, b); err != nil {
		return err
	}
	s.event(u, "changed backup settings", "repo", b.Repo, "daily", b.Auto, "key_changed", old == nil || old.Key != b.Key)
	return s.redirect(w, r, "/admin/backup", msg)
}

func (s *Server) backUpNow(w http.ResponseWriter, r *http.Request, u *store.User) error {
	b, err := s.store.AdminBackup(u)
	if err != nil {
		return err
	}
	if b == nil {
		return store.Invalid("Choose a repository first.")
	}
	// Leaving the page doesn't stop it halfway.
	res, err := s.backUp(context.WithoutCancel(r.Context()), *b, r.FormValue("shrink") != "")
	var p backup.Problem
	switch {
	case errors.Is(err, errBusy):
		return s.redirect(w, r, "/admin/backup", "!"+errBusy.Error())
	case errors.As(err, &p):
		return s.redirect(w, r, "/admin/backup", "") // the page says what went wrong
	case err != nil:
		return err
	}
	msg := "Already up to date: nothing has changed since the last backup."
	if res.Changed == 1 {
		msg = "Backed up 1 changed file."
	} else if res.Changed > 1 {
		msg = "Backed up " + strconv.Itoa(res.Changed) + " changed files."
	}
	return s.redirect(w, r, "/admin/backup", msg)
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.DeleteBackup(u); err != nil {
		return err
	}
	s.event(u, "turned off backups")
	return s.redirect(w, r, "/admin/backup", "Backups are off and Remy's copy of the key is deleted. You can remove the deploy key on GitHub too.")
}
