package backup_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"remy/internal/backup"
	"remy/internal/backup/backuptest"
)

func newKey(t *testing.T) (private, public string) {
	t.Helper()
	private, err := backup.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if public, err = backup.PublicKey(private); err != nil {
		t.Fatal(err)
	}
	return private, public
}

func wantProblem(t *testing.T, err error, text string) {
	t.Helper()
	var p backup.Problem
	if !errors.As(err, &p) || !strings.Contains(err.Error(), text) {
		t.Errorf("got %v, want a problem mentioning %q", err, text)
	}
}

func TestRun(t *testing.T) {
	s := backuptest.New(t)
	key, public := newKey(t)
	s.Allow(public, true)
	files := map[string][]byte{"rose/_box.json": []byte("{}"), "rose/crème.json": []byte("cream"), "rose/crème.jpg": {0xff, 0xd8, 0}, "a/_box.json": []byte("{}"), "a-b/_box.json": []byte("{}")}
	run := func(shrink bool) (backup.Result, error) {
		return s.Client.Run(context.Background(), "me/recipes", key, files, shrink)
	}
	expect := func(changed int) {
		t.Helper()
		res, err := run(false)
		if err != nil {
			t.Fatal(err)
		}
		if res.Changed != changed || res.Commit != s.Git("rev-parse", "main") {
			t.Errorf("%+v, want %d changed, at %s", res, changed, s.Git("rev-parse", "main"))
		}
		if out := s.Git("fsck", "--strict"); strings.Contains(out, "error") || strings.Contains(out, "missing") {
			t.Errorf("git finds the repository damaged: %s", out)
		}
	}
	expect(5) // into an empty repository
	if got := s.Git("show", "main:boxes/rose/crème.json"); got != "cream" {
		t.Errorf("stored %q", got)
	}
	expect(0)
	if n := s.Git("rev-list", "--count", "main"); n != "1" {
		t.Errorf("%s commits after nothing changed", n)
	}

	// Files that aren't Remy's stay, even when they were added elsewhere.
	blob := s.Git("hash-object", "-w", "HEAD")
	tree := s.Git("rev-parse", "main^{tree}")
	s.Git("read-tree", tree)
	s.Git("update-index", "--add", "--cacheinfo", "100644,"+blob+",README.md")
	s.Git("update-ref", "refs/heads/main", s.Git("commit-tree", s.Git("write-tree"), "-p", "main", "-m", "readme"))
	delete(files, "rose/crème.jpg")
	files["rose/crème.json"] = []byte("more cream")
	files["rose/soup.json"] = []byte("soup")
	expect(3)
	names := s.Git("ls-tree", "-r", "--name-only", "main")
	if !strings.Contains(names, "README.md") || strings.Contains(names, "crème.jpg") || !strings.Contains(names, "boxes/rose/soup.json") {
		t.Errorf("repository holds:\n%s", names)
	}
	if n := s.Git("rev-list", "--count", "main"); n != "3" {
		t.Errorf("%s commits, want 3", n)
	}

	// A nearly empty Remy doesn't quietly replace a full backup.
	for i := range 20 {
		files[fmt.Sprintf("a/%d.json", i)] = []byte("x")
	}
	expect(20)
	full := maps.Clone(files)
	files = map[string][]byte{"new/_box.json": []byte("{}")}
	if _, err := run(false); !errors.Is(err, backup.ErrShrink) {
		t.Errorf("shrank: %v", err)
	}
	files = full
	expect(0)
	files = map[string][]byte{"new/_box.json": []byte("{}")}
	if _, err := run(true); err != nil {
		t.Error(err)
	}
}

func TestRefusals(t *testing.T) {
	s := backuptest.New(t)
	key, public := newKey(t)
	files := map[string][]byte{"a/_box.json": []byte("{}")}
	ctx := context.Background()
	run := func(c *backup.Client, repo string) error {
		_, err := c.Run(ctx, repo, key, files, false)
		return err
	}
	wantProblem(t, run(s.Client, "me/recipes"), "didn't accept the key")
	s.Allow(public, false)
	wantProblem(t, run(s.Client, "me/recipes"), "Allow write access")
	s.Allow(public, true)
	wantProblem(t, run(s.Client, "me/other"), "me/other")
	s.SetPublic(true)
	wantProblem(t, run(s.Client, "me/recipes"), "is public")
	s.SetPublic(false)
	wantProblem(t, run(backup.NewClientFor(s.Addr, "http://127.0.0.1:1", s.HostKey), "me/recipes"), "couldn't reach")
	// Someone answering in GitHub's place.
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	other, _ := ssh.NewPublicKey(pub)
	wantProblem(t, run(backup.NewClientFor(s.Addr, s.Web, other), "me/recipes"), "couldn't prove")
	if _, err := s.Client.Run(ctx, "me/recipes", key, nil, true); err == nil {
		t.Error("backed up nothing")
	}
	if refs := s.Git("for-each-ref"); refs != "" {
		t.Errorf("something was written: %s", refs)
	}
	if err := run(s.Client, "me/recipes"); err != nil {
		t.Error(err)
	}
}

func TestParseRepo(t *testing.T) {
	for _, in := range []string{"me/my.recipes", " me/my.recipes ", "https://github.com/me/my.recipes", "https://github.com/me/my.recipes.git", "git@github.com:me/my.recipes.git", "ssh://git@github.com/me/my.recipes", "github.com/me/my.recipes/"} {
		if got, err := backup.ParseRepo(in); got != "me/my.recipes" || err != nil {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "me", "me/", "/me", "me/a/b", "me/..", "me/a b", "https://gitlab.com/me/a", "me/a?x", "-o/a", "me/a'b"} {
		if got, err := backup.ParseRepo(in); err == nil {
			t.Errorf("accepted %q as %q", in, got)
		}
	}
}

func TestCleanKey(t *testing.T) {
	key, _ := newKey(t)
	if got, err := backup.CleanKey("\r\n" + strings.ReplaceAll(key, "\n", "\r\n") + "  "); err != nil || got != key {
		t.Errorf("a pasted key came out as %q, %v", got, err)
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	locked, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = backup.CleanKey(string(pem.EncodeToMemory(locked)))
	wantProblem(t, err, "passphrase")
	_, public := newKey(t)
	_, err = backup.CleanKey(public)
	wantProblem(t, err, "isn't a private key")
}
