package web

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"remy/internal/store"
)

func TestPrintLink(t *testing.T) {
	t.Parallel()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := newServer(st)
	var log bytes.Buffer
	app.log = slog.New(slog.NewTextHandler(&log, nil))
	srv := httptest.NewServer(app.handler())
	kevin, safari := newBrowser(t, srv.URL), newBrowser(t, srv.URL)
	kevin.post("/setup", 200, "code", app.setupCode, "name", "Kevin", "email", "k@example.com", "password", "password1")
	_, recipe := kevin.post("/recipes", 200, "box", "kevins-recipes", "title", "Pie", "ingredients", "1 cup flour", "notes", "Use lard")

	// Safari isn't signed in, but can show and scale this one recipe.
	path, _ := kevin.post(recipe+"/print", 200)
	body := safari.get(path+"?scale=2", 200)
	has(t, body, "Pie", "2 cups flour", "Use lard", "data-print")
	if strings.Contains(body, recipe) || strings.Contains(body, `href="/account"`) {
		t.Error("the print page offers more than printing")
	}
	has(t, safari.get(recipe, 200), `action="/login"`)
	body, _ = safari.post(recipe+"/print", 200)
	has(t, body, `action="/login"`)
	safari.get(path+"/photo", 404)
	safari.get("/print/nope", 404)

	token := strings.TrimPrefix(path, "/print/")
	app.prints.mu.Lock()
	l := app.prints.links[token]
	l.expires = time.Now().Add(-time.Second)
	app.prints.links[token] = l
	app.prints.mu.Unlock()
	safari.get(path, 404)

	srv.Close() // waits until the last request has been logged
	if strings.Contains(log.String(), token) {
		t.Error("the log contains the print link")
	}
}
