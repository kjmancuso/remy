package importer

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"reflect"
	"strings"
	"testing"
	"time"

	"remy/internal/store"
)

func sample() store.Recipe {
	return store.Recipe{ID: "secret-id", Title: "Crème <brûlée>", Description: "Rich", Categories: []string{"Dessert"}, Rating: 5, Servings: "4",
		PrepTime: "10 min", CookTime: "40 min", TotalTime: "50 min", Ingredients: []string{"Custard:", "½ cup sugar"}, Directions: []string{"Whisk.", "Bake."},
		Notes: "Two\nlines", Nutrition: "Lots", Source: "A card", SourceURL: "https://example.com/a?b=c&d", GivenBy: "Someone",
		Created: time.Now(), Updated: time.Now(), Box: store.Box{ID: "private-slug", Name: "Kitchen", Keeper: "Rose", Members: map[string]string{"rose@example.com": "owner"}}}
}

func TestShareRoundTrip(t *testing.T) {
	var jpg bytes.Buffer
	_ = jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 10, 10)), nil)
	want := sample()
	want.ID, want.GivenBy, want.Created, want.Updated, want.Box, want.Origin = "", "", time.Time{}, time.Time{}, store.Box{}, "Rose, Kitchen"

	file, err := ShareFile(sample(), &store.Photo{Full: jpg.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"secret-id", "Someone", "rose@example.com", "private-slug", "created", "updated"} {
		if bytes.Contains(file, []byte(private)) {
			t.Errorf("the file gives away %q", private)
		}
	}
	got, pic, warning, err := Shared(file)
	if err != nil || warning != "" || pic == nil || !reflect.DeepEqual(got, want) {
		t.Errorf("file: got %+v, photo %v, %q, %v", got, pic != nil, warning, err)
	}

	code, err := ShareCode(sample())
	if err != nil {
		t.Fatal(err)
	}
	// As it might arrive in a quoted, wrapped message.
	mangled := "Try this!\n> " + code[:40] + "\r\n> " + code[40:90] + "\u200b" + code[90:] + "\nLove, Rose."
	for _, in := range []string{code, mangled} {
		if got, pic, _, err := Shared([]byte(in)); err != nil || pic != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("code: got %+v, %v", got, err)
		}
	}

	// Sharing it on keeps where it first came from.
	onward := got
	onward.Box = store.Box{Name: "Elsewhere"}
	file, _ = ShareFile(onward, nil)
	if got, _, _, _ := Shared(file); got.Origin != "Rose, Kitchen" {
		t.Errorf("origin became %q", got.Origin)
	}
}

func TestSharedStoredFile(t *testing.T) {
	b, _ := json.Marshal(sample()) // as in a box folder or a backup
	got, _, _, err := Shared(b)
	if err != nil || got.Title != "Crème <brûlée>" || got.ID != "" || got.GivenBy != "" || !got.Created.IsZero() {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestSharedRejects(t *testing.T) {
	code, _ := ShareCode(sample())
	var bomb bytes.Buffer
	gz := gzip.NewWriter(&bomb)
	_, _ = gz.Write(make([]byte, maxShared+10))
	gz.Close()
	flipped := []byte(code)
	flipped[len(flipped)/2] ^= 1
	for name, c := range map[string]struct{ in, want string }{
		"empty":     {"", "no share code"},
		"text":      {"hello", "no share code"},
		"cut short": {code[:len(code)-9], "end of the share code"},
		"middle":    {code[:50] + code[60:], "damaged"},
		"flipped":   {string(flipped), "damaged"},
		"bomb":      {codeStart + base64.RawStdEncoding.EncodeToString(bomb.Bytes()) + codeEnd, "too large"},
		"newer":     {`{"remy":2,"title":"x"}`, "newer version"},
		"not ours":  {`{"name":"x"}`, "no recipe"},
		"bad json":  {`{"title":`, "damaged"},
	} {
		if _, _, _, err := Shared([]byte(c.in)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if rec, pic, warning, err := Shared([]byte(`{"remy":1,"title":"x","photo":"bm9wZQ"}`)); err == nil {
		t.Errorf("accepted bad base64: %v %v %v", rec, pic, warning)
	}
	if _, pic, warning, err := Shared([]byte(`{"remy":1,"title":"x","photo":"bm9wZQ=="}`)); err != nil || pic != nil || warning == "" {
		t.Errorf("unreadable photo: %v, %q, %v", pic, warning, err)
	}
}
