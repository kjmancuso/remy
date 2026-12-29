package importer

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"remy/internal/photo"
	"remy/internal/store"
)

// One Remy passes a recipe to another as the JSON it stores, without what only
// means something at home. It travels either as a file, with its photo, or as a
// code to paste into a message: the same JSON, gzipped and in base64, without
// the photo, which would make it far too long.

const (
	shareVersion = 1
	codeStart    = "remy1:"
	codeEnd      = "." // shows that the whole code was copied
	maxShared    = 4 << 20
)

// ShareType marks a share file, so that another Remy can find it on a page.
const ShareType = "application/vnd.remy.recipe+json"

type shared struct {
	Remy int `json:"remy"`
	store.Recipe
	Photo []byte `json:"photo,omitempty"`

	// These hide the recipe's own fields, so they are neither sent nor read.
	ID        any `json:"id,omitempty"`
	GivenBy   any `json:"given_by,omitempty"`
	Created   any `json:"created,omitempty"`
	Updated   any `json:"updated,omitempty"`
	Link      any `json:"link,omitempty"`
	LinkNotes any `json:"link_notes,omitempty"`
}

func share(r store.Recipe) shared {
	if r.Origin == "" {
		r.Origin = r.Box.Label()
	}
	return shared{Remy: shareVersion, Recipe: r}
}

// ShareFile is a recipe as a file for another Remy.
func ShareFile(r store.Recipe, pic *store.Photo) ([]byte, error) {
	s := share(r)
	if pic != nil {
		s.Photo = pic.Full
	}
	return json.MarshalIndent(s, "", "  ")
}

// ShareCode is a recipe as text for another Remy.
func ShareCode(r store.Recipe) (string, error) {
	b, err := json.Marshal(share(r))
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if _, err := gz.Write(b); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	return codeStart + base64.RawStdEncoding.EncodeToString(buf.Bytes()) + codeEnd, nil
}

// Shared reads what ShareFile or ShareCode made, or a recipe file from a box
// folder. A code can have other text around it. The warning says what was left out.
func Shared(b []byte) (rec store.Recipe, pic *store.Photo, warning string, err error) {
	b = bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\ufeff")))
	if !bytes.HasPrefix(b, []byte("{")) {
		if b, err = decodeCode(string(b)); err != nil {
			return rec, nil, "", err
		}
	}
	var s shared
	if err := json.Unmarshal(b, &s); err != nil {
		return rec, nil, "", errors.New("that isn't a recipe from Remy, or it is damaged")
	}
	if s.Remy > shareVersion {
		return rec, nil, "", errors.New("it was shared by a newer version of Remy, so update this one first")
	}
	if strings.TrimSpace(s.Title) == "" {
		return rec, nil, "", errors.New("there is no recipe in it")
	}
	rec = s.Recipe
	rec.ID, rec.GivenBy, rec.Created, rec.Updated = "", "", time.Time{}, time.Time{}
	if len(s.Photo) > 0 {
		if pic, err = photo.Process(s.Photo); err != nil {
			pic, warning = nil, "its photo couldn't be read"
		}
	}
	return rec, pic, warning, nil
}

func decodeCode(text string) ([]byte, error) {
	_, code, ok := strings.Cut(text, codeStart)
	if !ok {
		return nil, errors.New("there is no share code in that text (they start with \"" + codeStart + "\")")
	}
	code, _, ok = strings.Cut(code, codeEnd)
	if !ok {
		return nil, errors.New("the end of the share code is missing, so copy all of it, up to the period")
	}
	// Messages and mail add line breaks, quote marks and invisible characters.
	code = strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' {
			return c
		}
		return -1
	}, code)
	damaged := errors.New("the share code is damaged, so copy it again or use a file")
	raw, err := base64.RawStdEncoding.DecodeString(code)
	if err != nil {
		return nil, damaged
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, damaged
	}
	b, err := io.ReadAll(io.LimitReader(gz, maxShared+1)) // also verifies the checksum
	if err != nil {
		return nil, damaged
	}
	if len(b) > maxShared {
		return nil, errors.New("that recipe is too large")
	}
	return b, nil
}

// Text is a recipe to read, print or paste anywhere.
func Text(r store.Recipe) string {
	var sb strings.Builder
	part := func(heading string, lines ...string) {
		if text := strings.TrimSpace(strings.Join(lines, "\n")); text != "" {
			sb.WriteString("\n" + heading + text + "\n")
		}
	}
	sb.WriteString(r.Title + "\n")
	part("", r.Description)
	var facts []string
	for _, f := range [][2]string{{"Serves", r.Servings}, {"Prep", r.PrepTime}, {"Cook", r.CookTime}, {"Total", r.TotalTime},
		{"Source", strings.TrimSpace(r.Source + " " + r.SourceURL)}} {
		if f[1] != "" {
			facts = append(facts, f[0]+": "+f[1])
		}
	}
	part("", facts...)
	part("INGREDIENTS\n", r.Ingredients...)
	var steps []string
	n := 0
	for _, d := range r.Directions {
		if !strings.HasSuffix(d, ":") { // not a heading
			n++
			d = strconv.Itoa(n) + ". " + d
		}
		steps = append(steps, d)
	}
	part("DIRECTIONS\n", steps...)
	part("NOTES\n", r.Notes)
	part("NUTRITION\n", r.Nutrition)
	return sb.String()
}
