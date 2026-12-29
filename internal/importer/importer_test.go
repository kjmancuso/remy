package importer

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"remy/internal/store"
)

const pageHTML = `<html><head><title>Pie | Site</title><meta property="og:site_name" content="Pie Site">
<script type="application/ld+json">{"@type":"Organization","name":"x"}</script>
<script type="application/ld+json">{"@graph":[{"@type":"WebPage"},{"@type":["Recipe","NewsArticle"],
"name":"Mac &amp; Cheese","description":"Good
 stuff","image":[{"@type":"ImageObject","url":"/pie.jpg"}],
"recipeIngredient":["1&nbsp;cup salt &amp; pepper","&frac12; cup  milk"],"recipeYield":["4","4 servings"],
"prepTime":"PT15M","cookTime":"PT1H30M","totalTime":"P0DT2H","recipeCategory":"Dinner, Pasta",
"recipeInstructions":[{"@type":"HowToSection","name":"Sauce","itemListElement":[{"@type":"HowToStep","text":"<p>Melt it.</p>"}]},{"@type":"HowToStep","text":"Bake at 350&deg;F."}],
"nutrition":{"calories":"300 kcal"}}]}</script></head></html>`

func TestPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/none" {
			w.Write([]byte("<title>Plain</title>"))
			return
		}
		w.Write([]byte(pageHTML))
	}))
	defer srv.Close()
	f := newFetcher(func(string, string, syscall.RawConn) error { return nil })
	r, img, err := f.Page(context.Background(), srv.URL+"/pie")
	if err != nil {
		t.Fatal(err)
	}
	want := store.Recipe{Title: "Mac & Cheese", Description: "Good stuff", Categories: []string{"Dinner", "Pasta"},
		Servings: "4 servings", PrepTime: "15 min", CookTime: "1 hr 30 min", TotalTime: "2 hr",
		Ingredients: []string{"1 cup salt & pepper", "½ cup milk"}, Directions: []string{"Sauce:", "Melt it.", "Bake at 350°F."},
		Nutrition: "Calories: 300 kcal", Source: "Pie Site", SourceURL: srv.URL + "/pie"}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("got  %+v\nwant %+v", r, want)
	}
	if img != srv.URL+"/pie.jpg" {
		t.Errorf("image %q", img)
	}
	if r, _, err := f.Page(context.Background(), srv.URL+"/none"); !errors.Is(err, ErrNoRecipe) || r.Title != "Plain" {
		t.Errorf("got %+v, %v", r, err)
	}
	// The real fetcher must not reach this machine.
	if _, _, err := NewFetcher().Page(context.Background(), srv.URL); err == nil || errors.Is(err, ErrNoRecipe) {
		t.Errorf("reached a loopback address: %v", err)
	}
}

func TestCheckPublic(t *testing.T) {
	for addr, ok := range map[string]bool{
		"93.184.216.34:443": true, "[2606:4700::1111]:443": true,
		"127.0.0.1:80": false, "10.1.2.3:80": false, "192.168.1.1:80": false, "169.254.169.254:80": false, "100.100.1.1:80": false,
		"0.0.0.0:80": false, "[::1]:80": false, "[fd00::1]:80": false, "[fe80::1]:80": false, "[::ffff:127.0.0.1]:80": false,
	} {
		if got := checkPublic("", addr, nil) == nil; got != ok {
			t.Errorf("%s allowed = %v", addr, got)
		}
	}
}

func TestPaprikaRoundTrip(t *testing.T) {
	var pic bytes.Buffer
	_ = jpeg.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 10, 10)), nil)
	in := store.Recipe{ID: "abc", Title: "Soup / Stew", Ingredients: []string{"1 onion", "2 carrots"}, Directions: []string{"Chop.", "Boil."},
		Categories: []string{"Dinner"}, Rating: 4, Notes: "Good", Servings: "4", Created: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)}
	var buf bytes.Buffer
	w := NewPaprikaWriter(&buf)
	if err := errors.Join(w.Add(in, &store.Photo{Full: pic.Bytes()}), w.Close()); err != nil {
		t.Fatal(err)
	}
	n, problems, err := Paprika(bytes.NewReader(buf.Bytes()), int64(buf.Len()), func(r store.Recipe, p *store.Photo) error {
		if r.Title != in.Title || r.Rating != 4 || !r.Created.Equal(in.Created) || p == nil || len(r.Ingredients) != 2 || r.Categories[0] != "Dinner" {
			t.Errorf("got %+v, photo %v", r, p != nil)
		}
		return nil
	})
	if n != 1 || len(problems) != 0 || err != nil {
		t.Errorf("n=%d problems=%v err=%v", n, problems, err)
	}
	if _, _, err := Paprika(strings.NewReader("nope"), 4, nil); err == nil {
		t.Error("accepted a file that isn't a zip")
	}
}
