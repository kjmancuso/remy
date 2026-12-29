package web

import (
	"bytes"
	"errors"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"remy/internal/store"
)

type browser struct {
	t    *testing.T
	base string
	c    *http.Client
}

func newBrowser(t *testing.T, base string) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t, base, &http.Client{Jar: jar}}
}

func (b *browser) do(req *http.Request, code int) (string, string) {
	b.t.Helper()
	res, err := b.c.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != code {
		b.t.Fatalf("%s %s: status %d, want %d\n%s", req.Method, req.URL, res.StatusCode, code, body)
	}
	return string(body), res.Request.URL.RequestURI()
}

func (b *browser) get(path string, code int) string {
	b.t.Helper()
	req, _ := http.NewRequest("GET", b.base+path, nil)
	body, _ := b.do(req, code)
	return body
}

func (b *browser) post(path string, code int, kv ...string) (string, string) {
	b.t.Helper()
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	req, _ := http.NewRequest("POST", b.base+path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", b.base)
	return b.do(req, code)
}

func has(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("page lacks %q", w)
		}
	}
}

func TestJourney(t *testing.T) {
	t.Parallel()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := newServer(st)
	srv := httptest.NewServer(app.handler())
	defer srv.Close()

	kevin := newBrowser(t, srv.URL)
	has(t, kevin.get("/", 200), "Welcome to Remy")
	body, _ := kevin.post("/setup", 200, "name", "Eve", "email", "eve@example.com", "password", "password1")
	has(t, body, "setup code isn&#39;t right")
	kevin.post("/setup", 200, "code", "WRONG", "name", "Eve", "email", "eve@example.com", "password", "password1")
	if has, _ := st.HasUsers(); has {
		t.Fatal("created an account without the setup code")
	}
	kevin.post("/setup", 200, "code", " "+strings.ToLower(app.setupCode), "name", "Kevin", "email", "k@example.com", "password", "password1")
	_, at := kevin.post("/boxes", 200, "name", "Grandma's Kitchen", "keeper", "Grandma Rose", "color", "red")
	if at != "/?box=grandmas-kitchen" {
		t.Fatalf("landed on %s", at)
	}
	body, _ = kevin.post("/recipes", 422, "box", "grandmas-kitchen", "title", " ", "notes", "keep me")
	has(t, body, "Give the recipe a title", "keep me")
	body, recipe := kevin.post("/recipes", 200, "box", "grandmas-kitchen", "title", "Pie <script>", "ingredients", "Crust:\r\n1 cup flour\r\n1 tsp salt",
		"directions", "Mix.\nBake 30 minutes.", "source_url", "javascript:alert(1)", "categories", "Dessert")
	has(t, body, "Pie &lt;script&gt;", "1 cup flour", "Grandma Rose")
	if strings.Contains(body, `href="javascript:`) || strings.Contains(body, "<script>\n") {
		t.Error("unsafe output")
	}
	has(t, kevin.get(recipe+"?scale=2", 200), "2 cups flour", "2 tsp salt", "make 2× the recipe", "data-print")
	has(t, kevin.get(recipe+"?scale=NaN", 200), "1 cup flour")
	id := strings.TrimPrefix(recipe, "/recipes/")

	// Pages that take no input all render.
	for _, p := range []string{"/", "/?q=flour&category=Dessert&sort=rating", recipe + "/edit", "/recipes/new", "/import", "/boxes", "/boxes/grandmas-kitchen",
		"/plan", "/groceries", "/account", "/static/app.css", "/static/app.js", "/static/manifest.webmanifest", "/static/icon.svg", "/static/apple-touch-icon.png"} {
		kevin.get(p, 200)
	}

	has(t, kevin.get("/account", 200), "Remy version: ")

	// Groceries, with a pantry staple.
	kevin.post("/pantry", 200, "name", "Salt")
	body = kevin.get("/groceries/add?scale=2&recipe="+id, 200)
	has(t, body, `value="0" checked`, `value="1">`, "in your pantry")
	body, _ = kevin.post("/groceries", 200, "text", "2 cups flour", "source", "Pie", "text", "2 tsp salt", "source", "Pie", "pick", "0")
	has(t, body, "<b>flour</b> 2 cups", "Baking")
	if strings.Contains(body, "<b>salt</b>") {
		t.Error("added an unticked item")
	}
	body, _ = kevin.post("/groceries", 200, "text", "3 lemons")
	has(t, body, "<b>lemons</b> 3")

	// Plan.
	body, _ = kevin.post("/plan", 200, "date", "2026-01-07", "slot", "Dinner", "recipe", id)
	has(t, body, "Monday", "Jan 5", "Shop for this week", recipe)
	has(t, kevin.get("/groceries/add?week=2026-01-05", 200), "1 cup flour")

	meal := regexp.MustCompile(`data-meal="(\w+)"`).FindStringSubmatch(body)[1]
	kevin.post("/plan/"+meal+"/move", 200, "date", "2026-01-09")
	body = kevin.get("/plan?week=2026-01-05", 200)
	if at := strings.Index(body, `data-meal="`+meal); at < strings.Index(body, `data-date="2026-01-09"`) || at > strings.Index(body, `data-date="2026-01-10"`) {
		t.Error("the meal isn't on the day it was moved to")
	}

	// Mom gets an account, and can read everything but change only her box.
	body, _ = kevin.post("/admin/users", 200, "name", "Mom", "email", "mom@example.com", "password", "password1")
	has(t, body, "Mom can now sign in", "Remove Mom")
	has(t, kevin.get("/boxes/grandmas-kitchen", 200), `<option value="mom@example.com">`)
	mom := newBrowser(t, srv.URL)
	has(t, mom.get(recipe, 200), `action="/login"`)
	mom.post("/login", 200, "email", "mom@example.com", "password", "password1")
	body = mom.get("/?box=grandmas-kitchen", 200)
	has(t, body, "Pie")
	if strings.Contains(body, `href="/admin"`) {
		t.Error("Mom is offered the admin page")
	}
	mom.get("/admin", 403)
	has(t, kevin.get("/", 200), `href="/admin">Admin</a>`)
	for _, p := range []string{"/admin", "/admin/backup", "/admin/links"} {
		has(t, kevin.get(p, 200), `aria-label="Admin"`, `href="`+p+`" aria-current="page"`)
	}
	mom.post("/admin/users", 403, "name", "X", "email", "x@example.com", "password", "password1")
	mom.post("/admin/password", 403, "email", "k@example.com", "password", "password1")
	mom.post("/admin/delete", 403, "email", "k@example.com")
	mom.post("/boxes/grandmas-kitchen/members/add", 403, "email", "mom@example.com", "role", "owner")
	if strings.Contains(body, "Add recipe") {
		t.Error("viewer is offered Add recipe")
	}
	if strings.Contains(mom.get(recipe, 200), recipe+"/edit") {
		t.Error("viewer is offered Edit")
	}
	mom.get(recipe+"/edit", 403)
	mom.post(recipe+"/delete", 403)
	mom.post(recipe, 403, "title", "Hijacked", "box", "grandmas-kitchen")
	mom.post("/boxes/grandmas-kitchen/delete", 403, "confirm", "Grandma's Kitchen")
	has(t, mom.get("/", 200), "Pie", "Add recipe")
	has(t, mom.get("/groceries", 200), "Your list is empty")
	body, _ = mom.post(recipe+"/copy", 200, "box", "moms-recipes")
	has(t, body, "Copied from Grandma Rose", "/edit")

	// Mom drags the same card onto her box: it is copied, and Undo removes the copy.
	library := mom.get("/?box=grandmas-kitchen", 200)
	has(t, library, `data-verb="copy"`, `data-drop="moms-recipes"`)
	if strings.Contains(library, `data-drop="grandmas-kitchen"`) {
		t.Error("a box she can't change accepts drops")
	}
	mom.post(recipe+"/move", 403, "box", "moms-recipes")
	body, _ = mom.post(recipe+"/copy", 200, "box", "moms-recipes", "stay", "1")
	has(t, body, "was copied to Mom, Mom&#39;s recipes", ">Undo<")
	undo := regexp.MustCompile(`action="(/recipes/\w+/delete)"`).FindStringSubmatch(body)
	body, _ = mom.post(undo[1], 200, "box", "", "stay", "1")
	has(t, body, "trash folder")

	// Kevin moves it and changes his mind.
	has(t, kevin.get("/", 200), `data-verb="move"`)
	has(t, kevin.get(recipe, 200), "Move into")
	body, _ = kevin.post(recipe+"/move", 200, "box", "kevins-recipes")
	has(t, body, "was moved to Kevin, Kevin&#39;s recipes", `action="`+recipe+`/move"`, `name="box" value="grandmas-kitchen"`)
	body, _ = kevin.post(recipe+"/move", 200, "box", "grandmas-kitchen", "stay", "1")
	has(t, body, "was moved to Grandma Rose")
	if strings.Contains(kevin.get("/", 200), ">Undo<") {
		t.Error("the message outstayed its page")
	}

	// Mom joins Kevin's grocery list, then leaves it.
	body, _ = kevin.post("/groceries/share", 200, "email", "mom@example.com")
	has(t, body, "joined yet")
	body = mom.get("/groceries", 200)
	has(t, body, "wants to share a grocery list")
	if strings.Contains(body, "lemons") {
		t.Error("Mom sees the list before joining")
	}
	body, _ = mom.post("/groceries/join", 200, "email", "k@example.com")
	has(t, body, "This is Kevin’s list", "<b>lemons</b> 3", "data-shared", `aria-label="Remove Salt"`, "shares these")
	mom.post("/groceries", 200, "text", "2 lemons")
	has(t, kevin.get("/groceries", 200), "<b>lemons</b> 5", "Shared with Mom")
	has(t, kevin.get("/groceries", 200), "It will be cleared for Mom too.")
	body, _ = kevin.post("/groceries/clear/all", 200)
	has(t, body, "Your list is empty", `aria-label="Remove Salt"`)
	has(t, mom.get("/groceries", 200), "Your list is empty")
	body, _ = mom.post("/groceries/leave", 200, "email", "k@example.com")
	has(t, body, "Your list is empty")

	// Mom puts Grandma's box first. Kevin's tabs stay as they were.
	tabs := func(b *browser) string {
		var ids []string
		for _, m := range regexp.MustCompile(`class="tab [^>]*href="/\?box=([^"]+)"`).FindAllStringSubmatch(b.get("/", 200), -1) {
			ids = append(ids, m[1])
		}
		return strings.Join(ids, " ")
	}
	kevins := tabs(kevin)
	mom.post("/box-order", 204, "box", "grandmas-kitchen", "box", "moms-recipes", "box", "kevins-recipes")
	if got := tabs(mom); got != "grandmas-kitchen moms-recipes kevins-recipes" {
		t.Errorf("Mom's tabs: %s", got)
	}
	if got := tabs(kevin); got != kevins {
		t.Errorf("Mom reordered Kevin's tabs: %s, were %s", got, kevins)
	}

	// Mom hides Grandma's box, which Kevin still sees.
	mom.post("/boxes/grandmas-kitchen/hide", 200, "hide", "true")
	has(t, mom.get("/boxes", 200), "<h2>Hidden</h2>", `aria-label="Show Grandma&#39;s Kitchen"`)
	if got := tabs(mom); got != "moms-recipes kevins-recipes" {
		t.Errorf("Mom's tabs after hiding a box: %s", got)
	}
	has(t, mom.get("/?q=nosuchthing", 200), "aren't searched")
	has(t, mom.get("/?box=grandmas-kitchen", 200), "Show it again", "Pie", `href="/?box=grandmas-kitchen"`)
	if got := tabs(kevin); got != kevins {
		t.Errorf("Mom hid a box from Kevin: %s", got)
	}
	mom.post("/boxes/grandmas-kitchen/hide", 200, "hide", "false")
	has(t, mom.get("/", 200), "Pie")
	mom.post("/boxes/nope/hide", 404)

	// The list view keeps the search, and is remembered until Cards is chosen.
	has(t, kevin.get("/?q=pie", 200), `data-live`, `id="results"`, `id="view"`, `class="cards"`, `href="/?q=pie&amp;view=list"`)
	req, _ := http.NewRequest("GET", srv.URL+"/?q=pie&view=list", nil)
	body, at = kevin.do(req, 200)
	has(t, body, `class="cards list"`, `data-verb="move"`)
	if at != "/?q=pie" {
		t.Errorf("choosing the list view landed on %s", at)
	}
	has(t, kevin.get("/", 200), `class="cards list"`)
	has(t, mom.get("/", 200), `class="cards"`)
	has(t, kevin.get("/?view=cards", 200), `class="cards"`)
	has(t, kevin.get("/", 200), `class="cards"`)

	// Colors follow the device until someone chooses, signed in or not.
	guest := newBrowser(t, srv.URL)
	has(t, guest.get("/login", 200), `<html lang="en">`)
	guest.post("/theme", 200, "theme", "dark")
	has(t, guest.get("/login", 200), `<html lang="en" data-theme="dark">`, `value="dark" aria-pressed="true"`)
	has(t, kevin.get("/", 200), `<html lang="en">`, `value="" aria-pressed="true"`)
	guest.post("/theme", 200, "theme", "light")
	has(t, guest.get("/login", 200), `<html lang="en" data-theme="light">`)
	guest.post("/theme", 200, "theme", "purple")
	has(t, guest.get("/login", 200), `<html lang="en">`)

	// Kevin gives Mom a recipe, which is then hers to change.
	_, gift := kevin.post("/recipes", 200, "box", "kevins-recipes", "title", "Gift")
	has(t, kevin.get(gift, 200), `<option value="moms-recipes">Mom (Mom&#39;s recipes)</option>`)
	has(t, kevin.get("/", 200), `data-owner="Mom" data-give="moms-recipes"`)
	if strings.Contains(mom.get(gift, 200), "Give recipe") {
		t.Error("Mom is offered to give away what isn't hers")
	}
	mom.post(gift+"/give", 403, "box", "kevins-recipes")
	body, _ = kevin.post(gift+"/give", 200, "box", "moms-recipes")
	has(t, body, "Gift was given to Mom, Mom&#39;s recipes")
	if strings.Contains(body, ">Undo<") {
		t.Error("offers an Undo that can't work")
	}
	has(t, mom.get(gift, 200), "Given by Kevin", gift+"/edit")
	kevin.get(gift+"/edit", 403)
	mom.post(gift+"/delete", 200)

	// Mom shares Grandma's pie, which she can only read, and Kevin's cousin adds
	// it to another Remy, once from the code and once from the file.
	st2, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app2 := newServer(st2)
	srv2 := httptest.NewServer(app2.handler())
	defer srv2.Close()
	cousin := newBrowser(t, srv2.URL)
	cousin.post("/setup", 200, "code", app2.setupCode, "name", "Cousin", "email", "c@example.com", "password", "password1")
	has(t, mom.get(recipe, 200), `href="`+recipe+`/share"`)
	code := regexp.MustCompile(`remy1:[^<]+`).FindString(mom.get(recipe+"/share", 200))
	upload := func(kv ...string) (string, string) {
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		_ = mw.WriteField("box", "cousins-recipes")
		if kv[0] == "file" {
			fw, _ := mw.CreateFormFile("file", "Pie.remy.json")
			_, _ = io.WriteString(fw, kv[1])
		} else {
			_ = mw.WriteField(kv[0], kv[1])
		}
		mw.Close()
		req, _ := http.NewRequest("POST", srv2.URL+"/import/shared", &form)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Referer", srv2.URL+"/import")
		return cousin.do(req, 200)
	}
	for _, in := range [][]string{{"code", html.UnescapeString(code)}, {"file", mom.get(recipe+"/share/file", 200)}} {
		body, at = upload(in...)
		has(t, body, "This copy is yours", "Pie &lt;script&gt;", "1 cup flour", "Copied from Grandma Rose", "/edit")
		if at == recipe {
			t.Error("the shared recipe kept its ID")
		}
		if strings.Contains(body, `href="javascript:`) {
			t.Error("a shared recipe brought an unsafe link")
		}
	}
	body, at = upload("code", "nonsense")
	has(t, body, "Import failed: there is no share code")
	if at != "/import" {
		t.Errorf("a bad code landed on %s", at)
	}
	if strings.Contains(newBrowser(t, srv.URL).get(recipe+"/share/file", 200), "flour") {
		t.Error("shared with someone who isn't signed in")
	}

	// Export, then import into Mom's box.
	export := mom.get("/boxes/grandmas-kitchen/export", 200)
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	_ = mw.WriteField("box", "moms-recipes")
	fw, _ := mw.CreateFormFile("file", "x.paprikarecipes")
	_, _ = io.WriteString(fw, export)
	mw.Close()
	req, _ = http.NewRequest("POST", srv.URL+"/import/paprika", &form)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	body, _ = mom.do(req, 200)
	has(t, body, "1 recipe imported")

	// The server won't fetch from its own network.
	body, _ = mom.post("/import/url", 200, "url", srv.URL, "box", "moms-recipes")
	has(t, body, "Import failed")

	// Requests from other sites, and strangers.
	req, _ = http.NewRequest("POST", srv.URL+recipe+"/delete", nil)
	req.Header.Set("Origin", "https://evil.example")
	kevin.do(req, 403)
	stranger := newBrowser(t, srv.URL)
	for _, p := range []string{"/", recipe, recipe + "/photo", "/boxes/grandmas-kitchen/export", "/plan"} {
		has(t, stranger.get(p, 200), `action="/login"`)
	}
	has(t, stranger.get("/admin", 200), `action="/login"`)
	stranger.get("/invite/nope", 404)
	for range maxAttempts {
		stranger.post("/login", 200, "email", "k@example.com", "password", "wrong")
	}
	body, _ = stranger.post("/login", 200, "email", "k@example.com", "password", "password1")
	has(t, body, "Too many attempts")
	body, _ = kevin.post("/admin/delete", 200, "email", "mom@example.com")
	has(t, body, "Mom was removed")
	has(t, mom.get("/", 200), `action="/login"`)
	kevin.post(recipe+"/delete", 200)
	kevin.get(recipe, 404)
}

func TestLocalPath(t *testing.T) {
	for in, want := range map[string]string{"/plan?week=1": "/plan?week=1", "//evil.com": "/", "https://evil.com": "/", `/\evil.com`: "/", "": "/", "/\t/evil.com": "/"} {
		if got := localPath(in); got != want {
			t.Errorf("localPath(%q) = %q", in, got)
		}
	}
}

func TestProbes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(st))
	defer srv.Close()
	b := newBrowser(t, srv.URL)
	b.get("/livez", 200)
	b.get("/healthz", 200) // even before the first account exists
	if left, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(left) > 0 {
		t.Errorf("left files behind: %v", left)
	}

	accounts := filepath.Join(dir, "accounts.json")
	if err := os.WriteFile(accounts, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if body := b.get("/healthz", 503); strings.Contains(body, dir) {
		t.Errorf("tells strangers too much: %q", body)
	}
	b.get("/livez", 200)
	if err := errors.Join(os.Remove(accounts), os.Rename(filepath.Join(dir, "boxes"), filepath.Join(dir, "gone"))); err != nil {
		t.Fatal(err)
	}
	b.get("/healthz", 503)
	if err := os.Rename(filepath.Join(dir, "gone"), filepath.Join(dir, "boxes")); err != nil {
		t.Fatal(err)
	}
	b.get("/healthz", 200) // recovers without a restart
}

func TestChangePassword(t *testing.T) {
	t.Parallel()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := newServer(st)
	srv := httptest.NewServer(app.handler())
	defer srv.Close()
	here, there := newBrowser(t, srv.URL), newBrowser(t, srv.URL)
	here.post("/setup", 200, "code", app.setupCode, "name", "K", "email", "k@example.com", "password", "password1")
	there.post("/login", 200, "email", "k@example.com", "password", "password1")
	body, _ := here.post("/account/password", 200, "current", "password1", "password", "password2")
	has(t, body, "Password changed")
	has(t, here.get("/account", 200), "Change password") // still signed in
	has(t, there.get("/account", 200), `action="/login"`)
}

func TestLimiterIsBounded(t *testing.T) {
	t.Parallel()
	l := limiter{seen: map[string][]time.Time{}}
	start := time.Now()
	for i := range maxTracked {
		l.seen[strconv.Itoa(i)] = []time.Time{start.Add(-time.Minute)}
	}
	for range maxAttempts {
		l.allow("victim@example.com")
	}
	for i := range 50 {
		if !l.allow("new" + strconv.Itoa(i)) {
			t.Fatal("a full table refused a new address")
		}
	}
	if len(l.seen) > maxTracked {
		t.Errorf("remembers %d addresses", len(l.seen))
	}
	if l.allow("victim@example.com") {
		t.Error("newer addresses pushed out a recent limit")
	}
}
