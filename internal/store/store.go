// Package store keeps Remy's data as JSON files:
//
//	accounts.json              logins and sessions
//	kitchen/<user id>.json     one person's meal plan, groceries and pantry
//	boxes/<box>/_box.json      a box's name, keeper and members
//	boxes/<box>/<recipe>.json  one recipe
//	boxes/<box>/<recipe>.jpg   its photo, with <recipe>.thumb.jpg beside it
//	trash/                     deleted recipes and boxes
//
// The files are the source of truth. Boxes are cached in memory and re-read
// when a file's size or modification time changes, so edits made with other
// programs show up. Only one Remy server should use a data folder at a time.
//
// Every method that touches a box or recipe takes the acting user. Every user can read
// everything; changes are limited to a box's members here, so handlers cannot
// forget to.
package store

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var (
	// ErrNotFound is also returned for things the user may not know exist.
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("you don't have permission to do that")
)

// Invalid is an error whose text is safe and useful to show to the user.
type Invalid string

func (e Invalid) Error() string { return string(e) }

const (
	boxFile = "_box.json"
	// How long reads may use the cache before checking the files again.
	// Writes always check first.
	rescanAfter = time.Second
)

type Store struct {
	dir string

	mu      sync.Mutex // guards everything below, and all file access
	boxes   map[string]*boxDir
	scanned time.Time
}

// stamp identifies a version of a file.
type stamp struct {
	mod  time.Time
	size int64
}

type boxDir struct {
	slug    string // folder name, and the box's ID
	stamp   stamp
	meta    Box
	ok      bool // meta was read successfully
	recipes map[string]*recipeFile
}

// damaged reports whether the box has a _box.json that can't be read, as
// opposed to being a folder that isn't a box.
func (b *boxDir) damaged() bool { return !b.ok && b.stamp != (stamp{}) }

type recipeFile struct {
	slug   string // file name without .json
	stamp  stamp
	recipe Recipe
	ok     bool
	photo  bool
}

func Open(dir string) (*Store, error) {
	for _, d := range []string{"boxes", "kitchen", "trash"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	s := &Store{dir: dir, boxes: map[string]*boxDir{}}
	if err := s.migrateAccounts(); err != nil {
		slog.Error("accounts can't be read", "err", err) // the health check reports this too
	}
	return s, s.scan(true)
}

// Check reports whether the data folder can be read and written. It does not
// wait for other work in progress, so a long import can't make it time out.
func (s *Store) Check() error {
	if _, err := os.ReadDir(filepath.Join(s.dir, "boxes")); err != nil {
		return err
	}
	if _, err := s.loadAccounts(); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, ".tmp-*")
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

// Counts says how much there is, for the startup log.
func (s *Store) Counts() (accounts, boxes, recipes int, err error) {
	err = s.read(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		accounts = len(a.Users)
		for _, b := range s.boxes {
			if b.ok {
				boxes++
				recipes += b.view("").Recipes
			}
		}
		return nil
	})
	return accounts, boxes, recipes, err
}

func (s *Store) boxPath(slug string) string { return filepath.Join(s.dir, "boxes", slug) }

// scan brings the cache up to date with the files.
func (s *Store) scan(force bool) error {
	if !force && time.Since(s.scanned) < rescanAfter {
		return nil
	}
	dirs, err := os.ReadDir(filepath.Join(s.dir, "boxes"))
	if err != nil {
		return err
	}
	found := map[string]*boxDir{}
	ids := map[string]bool{}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		b := s.boxes[d.Name()]
		if b == nil {
			b = &boxDir{slug: d.Name()}
		}
		if err := s.scanBox(b, ids); err != nil {
			return err
		}
		found[b.slug] = b
	}
	s.boxes, s.scanned = found, time.Now()
	return nil
}

func (s *Store) scanBox(b *boxDir, ids map[string]bool) error {
	files, err := os.ReadDir(s.boxPath(b.slug))
	if err != nil {
		return err
	}
	old := b.recipes
	b.recipes = map[string]*recipeFile{}
	hasMeta := false
	photos := map[string]bool{}
	for _, f := range files {
		name := f.Name()
		if photo, ok := strings.CutSuffix(name, ".jpg"); ok {
			photos[photo] = true
		}
		slug, isJSON := strings.CutSuffix(name, ".json")
		if !isJSON || strings.HasPrefix(name, ".") || f.IsDir() {
			continue
		}
		info, err := f.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		st := stamp{info.ModTime(), info.Size()}
		path := filepath.Join(s.boxPath(b.slug), name)
		if name == boxFile {
			hasMeta = true
			if st != b.stamp {
				b.stamp, b.meta = st, Box{}
				err := readJSON(path, &b.meta)
				if b.ok = err == nil; err != nil {
					slog.Warn("skipping a box that can't be read", "err", err)
				}
			}
			continue
		}
		r := old[slug]
		if r == nil || r.stamp != st {
			r = &recipeFile{slug: slug, stamp: st}
			err := readJSON(path, &r.recipe)
			if r.ok = err == nil; err != nil {
				slog.Warn("skipping a recipe that can't be read", "err", err)
			}
		}
		b.recipes[slug] = r
		// Files made or copied by hand need an ID of their own.
		if r.ok && (r.recipe.ID == "" || ids[r.recipe.ID]) {
			r.recipe.ID = newID()
			if r.recipe.Title == "" {
				r.recipe.Title = slug
			}
			if err := writeJSON(path, r.recipe); err != nil {
				slog.Warn("can't save a recipe's new ID", "err", err)
			} else if info, err := os.Stat(path); err == nil {
				r.stamp = stamp{info.ModTime(), info.Size()}
			}
		}
		ids[r.recipe.ID] = true
	}
	if !hasMeta {
		b.ok, b.stamp = false, stamp{}
	}
	for slug, r := range b.recipes {
		r.photo = photos[slug]
	}
	return nil
}

// read runs fn with an up-to-date cache.
func (s *Store) read(fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.scan(false); err != nil {
		return err
	}
	return fn()
}

// write runs fn, which changes files, and makes the next access rescan them.
func (s *Store) write(fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.scan(true); err != nil {
		return err
	}
	defer func() { s.scanned = time.Time{} }()
	return fn()
}

// toTrash moves a file or folder of the data directory into the trash.
func (s *Store) toTrash(path, stampedAt string) error {
	rel, err := filepath.Rel(filepath.Join(s.dir, "boxes"), path)
	if err != nil {
		return err
	}
	dst := filepath.Join(s.dir, "trash", stampedAt, rel)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.Rename(path, dst)
}

func trashStamp() string { return time.Now().Format("2006-01-02T15-04-05.000") }

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func writeJSON(path string, v any) error {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return writeFile(path, []byte(sb.String()))
}

// writeFile replaces a file in one step, so a crash never leaves half of one.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // fails harmlessly after the rename
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func newID() string { return strings.ToLower(rand.Text()[:12]) }

// slugify makes a readable file name: "Crème brûlée" becomes "creme-brulee".
func slugify(title, fallback string) string {
	var sb strings.Builder
	n, gap := 0, false
	for _, r := range norm.NFD.String(strings.ToLower(title)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if gap && n > 0 {
				sb.WriteByte('-')
			}
			sb.WriteRune(r)
			gap = false
			n++
		case unicode.Is(unicode.Mn, r) || r == '\'' || r == '’':
		default:
			gap = true
		}
		if n == 50 {
			break
		}
	}
	if n == 0 {
		return fallback
	}
	return norm.NFC.String(sb.String())
}

// freeSlug finds a name for which dir/name+ext does not exist yet.
func freeSlug(dir, base, ext string) string {
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name += "-" + strconv.Itoa(i)
		}
		if _, err := os.Lstat(filepath.Join(dir, name+ext)); errors.Is(err, fs.ErrNotExist) {
			return name
		}
	}
}
