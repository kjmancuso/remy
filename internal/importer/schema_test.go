package importer_test

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"remy/internal/importer"
	"remy/internal/photo"
	"remy/internal/store"
	"remy/internal/web"
)

// TestImportSharedPage publishes a recipe on one Remy and imports it by its link,
// as another Remy does and as other apps do, from schema.org data alone.
func TestImportSharedPage(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.Setup("Kevin", "k@example.com", "password1")
	if err != nil {
		t.Fatal(err)
	}
	var jpg bytes.Buffer
	_ = jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 10, 10)), nil)
	pic, err := photo.Process(jpg.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	in := store.Recipe{Title: `Mac & "Cheese" </script><script>alert(1)</script>`, Description: "Rich", Servings: "4 servings", PrepTime: "15 min",
		CookTime: "1 hr 30 min", TotalTime: "overnight", Ingredients: []string{"Sauce:", "½ cup milk", "Top:", "1 cup crumbs"},
		Directions: []string{"Heat the oven.", "Sauce:", "Melt.", "Stir.", "Top:", "Bake at 350°F."}, Notes: "Private note", Rating: 5,
		Categories: []string{"Dinner"}, Nutrition: "Calories: 300 kcal\nTasty", Source: "Old book", SourceURL: "https://example.com/mac"}
	id, err := st.CreateRecipe(u, "kevins-recipes", in, pic)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.MakeLink(u, id, false); err != nil {
		t.Fatal(err)
	}
	rec, err := st.Recipe(u, id)
	if err != nil {
		t.Fatal(err)
	}

	onlySchema := false
	remy := web.New(st)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if onlySchema && strings.Contains(r.URL.Path, "/download/") {
			http.NotFound(w, r)
			return
		}
		remy.ServeHTTP(w, r)
	}))
	defer srv.Close()
	link := srv.URL + "/p/" + rec.Link
	f := importer.NewOpenFetcher()

	want := store.Recipe{Title: in.Title, Description: "Rich", Servings: "4 servings", PrepTime: "15 min", CookTime: "1 hr 30 min", TotalTime: "overnight",
		Ingredients: in.Ingredients, Directions: in.Directions, Nutrition: in.Nutrition, Source: "Old book", SourceURL: "https://example.com/mac"}
	got, img, err := f.Page(context.Background(), link)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("from Remy: %v\ngot  %+v\nwant %+v", err, got, want)
	}
	if b, err := f.Image(context.Background(), img); err != nil || !bytes.Equal(b, pic.Full) {
		t.Errorf("photo %q: %v", img, err)
	}

	onlySchema = true
	want.TotalTime, want.Nutrition = "", "Calories: 300 kcal"
	want.Ingredients = []string{"½ cup milk", "1 cup crumbs"}
	got, img, err = f.Page(context.Background(), link)
	// Other sites write HTML in these fields, so tags in a title are dropped.
	if !strings.HasPrefix(got.Title, `Mac & "Cheese"`) {
		t.Errorf("title %q", got.Title)
	}
	got.Title = want.Title
	if err != nil || !reflect.DeepEqual(got, want) || !strings.HasPrefix(img, link+"/photo") {
		t.Errorf("from schema.org: %v, image %q\ngot  %+v\nwant %+v", err, img, got, want)
	}

	res, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	page, _ := io.ReadAll(res.Body)
	for _, bad := range []string{"<script>alert", "Private note", "Dinner"} {
		if strings.Contains(string(page), bad) {
			t.Errorf("the page contains %q", bad)
		}
	}
}
