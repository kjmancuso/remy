package importer

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"remy/internal/photo"
	"remy/internal/store"
)

// A .paprikarecipes file is a zip of .paprikarecipe files, each of which is
// gzipped JSON.

const maxPaprikaRecipe = 60 << 20 // uncompressed, including its photo

type paprikaRecipe struct {
	UID         string   `json:"uid"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Ingredients string   `json:"ingredients"`
	Directions  string   `json:"directions"`
	Notes       string   `json:"notes"`
	Nutrition   string   `json:"nutritional_info"`
	Source      string   `json:"source"`
	SourceURL   string   `json:"source_url"`
	Servings    string   `json:"servings"`
	PrepTime    string   `json:"prep_time"`
	CookTime    string   `json:"cook_time"`
	TotalTime   string   `json:"total_time"`
	Difficulty  string   `json:"difficulty"`
	Rating      int      `json:"rating"`
	Categories  []string `json:"categories"`
	Created     string   `json:"created"`
	PhotoData   string   `json:"photo_data"`
}

const paprikaTime = "2006-01-02 15:04:05"

// Paprika reads an export and calls add for each recipe. Recipes that cannot
// be read are described in problems rather than stopping the import; an error
// from add stops it.
func Paprika(r io.ReaderAt, size int64, add func(store.Recipe, *store.Photo) error) (n int, problems []string, err error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return 0, nil, errors.New("that isn't a .paprikarecipes file")
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".paprikarecipe") {
			continue
		}
		rec, pic, warning, err := readPaprika(f)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", f.Name, err))
			continue
		}
		if warning != "" {
			problems = append(problems, rec.Title+": "+warning)
		}
		if err := add(rec, pic); err != nil {
			return n, problems, err
		}
		n++
	}
	if n == 0 && len(problems) == 0 {
		return 0, nil, errors.New("there are no recipes in that file")
	}
	return n, problems, nil
}

func readPaprika(f *zip.File) (rec store.Recipe, pic *store.Photo, warning string, err error) {
	rc, err := f.Open()
	if err != nil {
		return rec, nil, "", err
	}
	defer rc.Close()
	gz, err := gzip.NewReader(rc)
	if err != nil {
		return rec, nil, "", errors.New("not a Paprika recipe")
	}
	b, err := io.ReadAll(io.LimitReader(gz, maxPaprikaRecipe+1))
	if err != nil {
		return rec, nil, "", err
	}
	if len(b) > maxPaprikaRecipe {
		return rec, nil, "", errors.New("too large")
	}
	var p paprikaRecipe
	if err := json.Unmarshal(b, &p); err != nil {
		return rec, nil, "", errors.New("not a Paprika recipe")
	}
	if strings.TrimSpace(p.Name) == "" {
		return rec, nil, "", errors.New("it has no name")
	}
	rec = store.Recipe{
		Title: p.Name, Description: p.Description, Notes: p.Notes, Nutrition: p.Nutrition,
		Ingredients: strings.Split(p.Ingredients, "\n"), Directions: strings.Split(p.Directions, "\n"),
		Source: p.Source, SourceURL: p.SourceURL, Servings: p.Servings, PrepTime: p.PrepTime, CookTime: p.CookTime,
		TotalTime: p.TotalTime, Rating: p.Rating, Categories: p.Categories,
	}
	if p.Difficulty != "" {
		rec.Notes = strings.TrimSpace(rec.Notes + "\n\nDifficulty: " + p.Difficulty)
	}
	if t, err := time.ParseInLocation(paprikaTime, p.Created, time.Local); err == nil {
		rec.Created = t.UTC()
	}
	if p.PhotoData != "" {
		raw, err := base64.StdEncoding.DecodeString(p.PhotoData)
		if err == nil {
			pic, err = photo.Process(raw)
		}
		if err != nil {
			warning = "imported without its photo, which couldn't be read"
		}
	}
	return rec, pic, warning, nil
}

// PaprikaWriter creates a .paprikarecipes file.
type PaprikaWriter struct{ zw *zip.Writer }

func NewPaprikaWriter(w io.Writer) *PaprikaWriter { return &PaprikaWriter{zip.NewWriter(w)} }

func (w *PaprikaWriter) Add(r store.Recipe, pic *store.Photo) error {
	p := paprikaRecipe{
		UID: r.ID, Name: r.Title, Description: r.Description, Notes: r.Notes, Nutrition: r.Nutrition,
		Ingredients: strings.Join(r.Ingredients, "\n"), Directions: strings.Join(r.Directions, "\n\n"),
		Source: r.Source, SourceURL: r.SourceURL, Servings: r.Servings, PrepTime: r.PrepTime, CookTime: r.CookTime,
		TotalTime: r.TotalTime, Rating: r.Rating, Categories: r.Categories, Created: r.Created.Local().Format(paprikaTime),
	}
	if p.Categories == nil {
		p.Categories = []string{}
	}
	if pic != nil {
		p.PhotoData = base64.StdEncoding.EncodeToString(pic.Full)
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(b); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	name := strings.Map(func(c rune) rune {
		if c < ' ' || strings.ContainsRune(`/\:*?"<>|`, c) {
			return '-'
		}
		return c
	}, r.Title)
	f, err := w.zw.CreateHeader(&zip.FileHeader{Name: name + " " + r.ID + ".paprikarecipe", Method: zip.Store})
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	return err
}

func (w *PaprikaWriter) Close() error { return w.zw.Close() }
