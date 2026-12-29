package web

import (
	"html"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"remy/internal/backup/backuptest"
	"remy/internal/store"
)

func TestBackups(t *testing.T) {
	t.Parallel()
	github := backuptest.New(t)
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	app := newServer(st)
	app.backups = github.Client
	srv := httptest.NewServer(app.handler())
	defer srv.Close()
	kevin, mom := newBrowser(t, srv.URL), newBrowser(t, srv.URL)
	kevin.post("/setup", 200, "code", app.setupCode, "name", "Kevin", "email", "k@example.com", "password", "password1")
	kevin.post("/recipes", 200, "box", "kevins-recipes", "title", "Pie")
	kevin.post("/admin/users", 200, "name", "Mom", "email", "mom@example.com", "password", "password1")
	mom.post("/login", 200, "email", "mom@example.com", "password", "password1")

	mom.get("/admin/backup", 403)
	for _, p := range []string{"/admin/backup", "/admin/backup/run", "/admin/backup/delete"} {
		mom.post(p, 403, "repo", "me/recipes")
	}
	has(t, kevin.get("/admin/backup", 200), "Set up")
	body, _ := kevin.post("/admin/backup", 200, "repo", "nonsense")
	has(t, body, "owner/name")
	body, _ = kevin.post("/admin/backup", 200, "repo", "https://github.com/me/recipes", "auto", "1")
	has(t, body, "me/recipes", "Nothing has been backed up here yet", "with a new key")
	if strings.Contains(body, "PRIVATE KEY-----\n") {
		t.Error("the page shows the private key")
	}
	publicRE := regexp.MustCompile(`value="(ssh-ed25519 [^"]+)"`)
	public := html.UnescapeString(publicRE.FindStringSubmatch(body)[1])
	if info, err := os.Stat(filepath.Join(dir, "backup.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("backup.json: %v, %v", info, err)
	}

	body, _ = kevin.post("/admin/backup/run", 200)
	has(t, body, "didn&#39;t accept the key", "failed.")
	app.backingUp.Lock()
	body, _ = kevin.post("/admin/backup/run", 200)
	has(t, body, "already running")
	app.backingUp.Unlock()
	github.Allow(public, true)
	body, _ = kevin.post("/admin/backup/run", 200)
	has(t, body, "Backed up 3 changed files", "Last backed up", github.Git("rev-parse", "main"))
	if strings.Contains(body, "failed.") {
		t.Error("still shows the old failure")
	}
	body, _ = kevin.post("/admin/backup/run", 200)
	has(t, body, "Already up to date")
	files := github.Git("ls-tree", "-r", "--name-only", "main")
	if files != "boxes/kevins-recipes/_box.json\nboxes/kevins-recipes/pie.json\nboxes/moms-recipes/_box.json" {
		t.Errorf("backed up:\n%s", files)
	}

	// Saving keeps the key and the history, until the repository changes.
	body, _ = kevin.post("/admin/backup", 200, "repo", "me/recipes")
	has(t, html.UnescapeString(body), public, "Last backed up")
	body, _ = kevin.post("/admin/backup", 200, "repo", "me/other")
	if next := publicRE.FindStringSubmatch(body)[1]; html.UnescapeString(next) == public || !strings.Contains(body, "Nothing has been backed up") {
		t.Error("another repository needs a key of its own")
	}
	kevin.post("/admin/backup/delete", 200)
	if _, err := os.Stat(filepath.Join(dir, "backup.json")); !os.IsNotExist(err) {
		t.Errorf("the key is still there: %v", err)
	}
}

func TestBackupDue(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	for _, c := range []struct {
		why  string
		b    *store.Backup
		want bool
	}{
		{"not set up", nil, false},
		{"never done by hand", &store.Backup{Auto: true}, false},
		{"done today", &store.Backup{Auto: true, LastOK: ago(time.Hour), LastTry: ago(time.Hour)}, false},
		{"a day old", &store.Backup{Auto: true, LastOK: ago(25 * time.Hour), LastTry: ago(25 * time.Hour)}, true},
		{"just failed", &store.Backup{Auto: true, LastOK: ago(25 * time.Hour), LastTry: ago(time.Minute)}, false},
		{"turned off", &store.Backup{LastOK: ago(25 * time.Hour), LastTry: ago(25 * time.Hour)}, false},
	} {
		if got := backupDue(c.b, now); got != c.want {
			t.Errorf("%s: %v", c.why, got)
		}
	}
}
