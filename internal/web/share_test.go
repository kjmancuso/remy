package web

import (
	"bytes"
	"image"
	"image/jpeg"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"remy/internal/importer"
	"remy/internal/photo"
	"remy/internal/store"
)

func TestPublicLink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	app := newServer(st)
	var log bytes.Buffer
	app.log = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := httptest.NewServer(app.handler())
	defer srv.Close()
	kevin, mom, guest := newBrowser(t, srv.URL), newBrowser(t, srv.URL), newBrowser(t, srv.URL)
	kevin.post("/setup", 200, "code", app.setupCode, "name", "Kevin", "email", "k@example.com", "password", "password1")
	kevin.post("/admin/users", 200, "name", "Mom", "email", "mom@example.com", "password", "password1")
	mom.post("/login", 200, "email", "mom@example.com", "password", "password1")
	kevin.post("/boxes", 200, "name", "Private Kitchen", "keeper", "Grandma Rose", "color", "red")
	_, recipe := kevin.post("/recipes", 200, "box", "private-kitchen", "title", "Pie", "description", "Flaky", "ingredients", "Crust:\n1 cup flour",
		"directions", "Crust:\nMix.\nBake.", "notes", "Mom hates this", "rating", "3", "categories", "Zcategory", "servings", "8", "source", "A card")

	// A picture dropped in by hand can hold a location.
	var pic bytes.Buffer
	_ = jpeg.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 20, 10)), nil)
	exif := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, 20}, "Exif\x00\x00GPS-SECRET.."...)
	if err := os.WriteFile(filepath.Join(dir, "boxes/private-kitchen/pie.jpg"), append(exif, pic.Bytes()[2:]...), 0o600); err != nil {
		t.Fatal(err)
	}

	// Only people who can change the recipe can publish it.
	mom.post(recipe+"/link", 403)
	if strings.Contains(mom.get(recipe+"/share", 200), "Create link") {
		t.Error("Mom is offered a link to what isn't hers")
	}
	guest.get("/p/", 404)
	guest.get("/p/x", 404)

	addr := regexp.MustCompile(`/p/\w{26}`)
	body, _ := kevin.post(recipe+"/link", 200)
	link := addr.FindString(body)
	if link == "" {
		t.Fatal("no link was made")
	}
	has(t, body, srv.URL+link, "left out", "Stop sharing")
	has(t, kevin.get(recipe, 200), "public link")
	mom.post(recipe+"/link/stop", 403)

	id := strings.TrimPrefix(recipe, "/recipes/")
	private := []string{"Rose", "Private Kitchen", "private-kitchen", "Mom hates", "Zcategory", "Rating", "Kevin", "example.com", id, `href="/plan"`, "GPS-SECRET", "/edit"}
	clean := func(what, body string) {
		t.Helper()
		for _, p := range private {
			if strings.Contains(body, p) {
				t.Errorf("%s gives away %q", what, p)
			}
		}
	}
	for _, b := range []*browser{guest, kevin} { // the owner sees the same page
		body = b.get(link+"?scale=2", 200)
		has(t, body, "Pie", "Flaky", "2 cups flour", "Bake.", "A card", link+"/photo", link+"/download/paprika")
		clean("the page", body)
	}
	jpg := guest.get(link+"/photo", 200)
	clean("the photo", jpg)
	if _, err := jpeg.Decode(strings.NewReader(jpg)); err != nil {
		t.Error(err)
	}
	text := guest.get(link+"/download/text", 200)
	clean("the text", text)
	if want := "Pie\n\nFlaky\n\nServes: 8\nSource: A card\n\nINGREDIENTS\nCrust:\n1 cup flour\n\nDIRECTIONS\nCrust:\n1. Mix.\n2. Bake.\n"; text != want {
		t.Errorf("got text %q", text)
	}
	file := guest.get(link+"/download/remy", 200)
	clean("the Remy file", file)
	rec, p, warning, err := importer.Shared([]byte(file))
	if err != nil || warning != "" || p == nil || rec.Title != "Pie" || rec.Origin != "" || rec.Rating != 0 || rec.Notes != "" {
		t.Errorf("Remy file: %+v, %v, %q, %v", rec, p != nil, warning, err)
	}
	zip := guest.get(link+"/download/paprika", 200)
	n, problems, err := importer.Paprika(strings.NewReader(zip), int64(len(zip)), func(r store.Recipe, p *store.Photo) error {
		if r.Title != "Pie" || p == nil || r.Notes != "" || r.Rating != 0 || len(r.Categories) != 0 {
			t.Errorf("Paprika file: %+v, %v", r, p != nil)
		}
		return nil
	})
	if n != 1 || len(problems) != 0 || err != nil {
		t.Errorf("Paprika file: %d, %v, %v", n, problems, err)
	}
	schema := guest.get(link+"/download/schema", 200)
	clean("the schema.org file", schema)
	has(t, schema, `"@type": "Recipe"`, `"1 cup flour"`, srv.URL+link+"/photo")
	has(t, guest.get(link, 200), `<script type="application/ld+json">{"@context":"https://schema.org"`, `href="`+link+`/download/remy"`)
	kevin.post("/import/url", 200, "url", srv.URL+link, "box", "private-kitchen") // refused, but logged
	guest.get(link+"/download/nope", 404)
	guest.get(link+"/edit", 404)
	has(t, guest.get(recipe, 200), `action="/login"`)

	// Editing keeps the link. What Kevin sends to another Remy doesn't have it.
	kevin.post(recipe, 200, "box", "private-kitchen", "title", "Better pie", "notes", "Mom hates this")
	has(t, guest.get(link, 200), "Better pie")
	if strings.Contains(kevin.get(recipe+"/share/file", 200), link[3:]) {
		t.Error("the share file has the link in it")
	}
	_, copied := mom.post(recipe+"/copy", 200, "box", "moms-recipes")
	if strings.Contains(mom.get(strings.TrimSuffix(copied, "/edit"), 200), "public link") {
		t.Error("the copy is public")
	}

	// Stopping it ends every address. The next link is new and can have notes.
	kevin.post(recipe+"/link/stop", 200)
	for _, p := range []string{"", "/photo", "/download/text", "/download/remy", "/download/paprika"} {
		guest.get(link+p, 404)
	}
	body, _ = kevin.post(recipe+"/link", 200, "notes", "1")
	next := addr.FindString(body)
	if next == link {
		t.Error("the old link came back")
	}
	has(t, guest.get(next, 200), "Mom hates this")

	// Giving a recipe away, or deleting it, ends its link.
	kevin.post(recipe+"/give", 200, "box", "moms-recipes")
	guest.get(next, 404)
	body, _ = mom.post(recipe+"/link", 200)
	ended := addr.FindString(body)

	// The admin sees every link, and can stop one on a recipe they can't change.
	mom.get("/admin/links", 403)
	mom.post("/admin/links/stop", 403, "recipe", id)
	has(t, kevin.get("/admin/links", 200), srv.URL+ended, "Better pie", "Mom, Mom&#39;s recipes", "left out")
	kevin.post(recipe+"/link/stop", 403)
	body, _ = kevin.post("/admin/links/stop", 200, "recipe", id)
	has(t, body, "Better pie is no longer shared", "No recipes are shared publicly")
	guest.get(ended, 404)
	has(t, mom.get(recipe, 200), "Better pie", "/edit")

	body, _ = mom.post(recipe+"/link", 200)
	last := addr.FindString(body)
	guest.get(last, 200)
	mom.post(recipe+"/delete", 200)
	guest.get(last, 404)

	srv.Close()
	has(t, log.String(), "path=/p/(link)/photo", "made a public link", "url=http://"+strings.TrimPrefix(srv.URL, "http://")+"/p/(link) ")
	for _, l := range []string{link, next, last} {
		if strings.Contains(log.String(), l[3:]) {
			t.Error("the log contains a link")
		}
	}
}

func TestPlainJPEG(t *testing.T) {
	var pic bytes.Buffer
	_ = jpeg.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 20, 10)), nil)
	p, err := photo.Process(pic.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if same, err := withoutMetadata(p); err != nil || same != p {
		t.Error("Remy's own pictures are encoded again on every request")
	}
}

// Chat apps read these to show a card under a link.
func TestLinkPreview(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	app := newServer(st)
	srv := httptest.NewServer(app.handler())
	defer srv.Close()
	kevin, guest := newBrowser(t, srv.URL), newBrowser(t, srv.URL)
	kevin.post("/setup", 200, "code", app.setupCode, "name", "Kevin", "email", "k@example.com", "password", "password1")
	kevin.post("/boxes", 200, "name", "Kitchen", "color", "red")
	publish := func(kv ...string) string {
		t.Helper()
		_, recipe := kevin.post("/recipes", 200, append([]string{"box", "kitchen", "directions", "Bake."}, kv...)...)
		body, _ := kevin.post(recipe+"/link", 200)
		return regexp.MustCompile(`/p/\w{26}`).FindString(body)
	}
	pie := publish("title", `Mom's "best" pie`, "description", "Flaky\nand <b>good</b>", "ingredients", strings.Repeat("1 cup flour\n", 500))
	var pic bytes.Buffer
	_ = jpeg.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 20, 10)), nil)
	photos, _ := filepath.Glob(filepath.Join(dir, "boxes/kitchen/*best*.json"))
	if len(photos) != 1 {
		t.Fatalf("found %q", photos)
	}
	if err := os.WriteFile(strings.TrimSuffix(photos[0], ".json")+".jpg", pic.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	soup := publish("title", "Soup", "ingredients", "Broth:\n1 onion\n2 carrots") // also makes the store notice the photo

	// The addresses are full ones, with the scheme that a proxy reports.
	req, _ := http.NewRequest("GET", srv.URL+pie, nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	page, _ := guest.do(req, 200)
	base := "https://" + strings.TrimPrefix(srv.URL, "http://") + pie
	has(t, page, `property="og:title" content="Mom&#39;s &#34;best&#34; pie"`, `property="og:url" content="`+base+`"`,
		`property="og:description" content="Flaky and &lt;b&gt;good&lt;/b&gt;"`, `property="og:image" content="`+base+`/photo?v=`, "summary_large_image")

	page = guest.get(soup, 200)
	has(t, page, `property="og:description" content="1 onion, 2 carrots"`, `content="summary"`)
	if strings.Contains(page, "og:image") {
		t.Error("a recipe without a photo has a picture in its preview")
	}

	// HEAD answers as GET does, without the body.
	for path, kind := range map[string]string{pie: "text/html; charset=utf-8", pie + "/photo": "image/jpeg"} {
		body := guest.get(path, 200)
		res, err := http.Head(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != kind || res.ContentLength != int64(len(body)) {
			t.Errorf("HEAD %s: %s, %q, %d bytes, want %d", path, res.Status, res.Header.Get("Content-Type"), res.ContentLength, len(body))
		}
	}
	req, _ = http.NewRequest("HEAD", srv.URL+"/p/x", nil)
	guest.do(req, 404)
}

func TestPreviewText(t *testing.T) {
	got := []rune(previewText(store.Recipe{Description: strings.Repeat("é", 500)}))
	if len(got) != maxPreview || got[maxPreview-1] != '…' {
		t.Errorf("got %d characters: %s", len(got), string(got))
	}
	if got := previewText(store.Recipe{}); got != "" {
		t.Errorf("got %q for an empty recipe", got)
	}
}
