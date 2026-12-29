package web

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"remy/internal/store"
)

func TestLogs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	app := newServer(st)
	var out bytes.Buffer
	app.log = slog.New(slog.NewTextHandler(&out, nil))
	srv := httptest.NewServer(app.handler())
	b := newBrowser(t, srv.URL)
	b.post("/setup", 200, "code", app.setupCode, "name", "K", "email", "k@example.com", "password", "sesame-one")
	_, recipe := b.post("/recipes", 200, "box", "ks-recipes", "title", "Pie\nlevel=ERROR msg=forged")
	b.get("/?q=embarrassing", 200)
	b.get("/recipes/nope", 404)
	b.get(recipe+"/photo", 404)
	b.get("/livez", 200)
	b.get("/static/app.css", 200)
	req, _ := http.NewRequest("POST", srv.URL+recipe+"/delete", nil)
	req.Header.Set("Origin", "https://evil.example")
	b.do(req, 403)
	b.post("/logout", 200)
	b.post("/login", 200, "email", "k@example.com", "password", "sesame-two")
	b.post("/login", 200, "email", "sesame-three", "password", "x")
	b.post("/login", 200, "email", "k@example.com", "password", "sesame-one")
	boxes, gone := filepath.Join(dir, "boxes"), filepath.Join(dir, "gone")
	if err := os.Rename(boxes, gone); err != nil {
		t.Fatal(err)
	}
	b.get("/healthz", 503)
	b.get("/healthz", 503)
	if err := os.Rename(gone, boxes); err != nil {
		t.Fatal(err)
	}
	b.get("/healthz", 200)
	srv.Close() // waits until the last request has been logged
	got := out.String()

	has(t, got, `msg="created the first account" user=k@example.com`, `msg="added a recipe" user=k@example.com`,
		"path=/recipes/nope status=404", `user=k@example.com reason="not found"`, `reason="came from another site"`,
		`msg="signed out"`, `level=WARN msg="sign-in failed" email=k@example.com`, `email="(not an email address)"`,
		`msg="signed in" user=k@example.com`, `msg="health check passing again"`)
	for _, secret := range []string{"sesame", "embarrassing", "/livez", "/static/", "/photo", "\nlevel=ERROR msg=forged"} {
		if strings.Contains(got, secret) {
			t.Errorf("the log contains %q:\n%s", secret, got)
		}
	}
	for _, c := range b.c.Jar.Cookies(req.URL) {
		if c.Value != "" && strings.Contains(got, c.Value) {
			t.Errorf("the log contains the cookie %s", c.Name)
		}
	}
	if n := strings.Count(got, "health check failing"); n != 1 {
		t.Errorf("a failing health check was logged %d times", n)
	}
}
