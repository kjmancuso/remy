//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Two Stores on one folder stand in for two processes: they share no memory,
// and flock keeps them apart as it does processes.

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	check(t, err)
	return s
}

// promptly fails the test if fn has to wait.
func promptly(t *testing.T, what string, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s waited for the lock", what)
	}
}

func TestTwoProcessesLoseNothing(t *testing.T) {
	f := setup(t)
	stores := []*Store{f.Store, open(t, f.dir)}
	const workers, each = 4, 8
	var wg sync.WaitGroup
	for _, s := range stores {
		for range workers {
			wg.Go(func() {
				for range each {
					if err := s.AddGroceries(f.mom, []GroceryLine{{"1 onion", ""}}); err != nil {
						t.Error(err)
					}
				}
			})
		}
	}
	wg.Wait()
	for i, s := range stores {
		g, err := s.Groceries(f.mom)
		check(t, err)
		if want := float64(len(stores) * workers * each); len(g) != 1 || g[0].Quantity != want {
			t.Errorf("store %d has %+v, want %v onions", i, g, want)
		}
	}
}

func TestLockHeldElsewhere(t *testing.T) {
	f := setup(t)
	check(t, f.AddPantry(f.mom, "salt"))
	other := open(t, f.dir)
	unlock, err := other.lockFiles()
	check(t, err)
	release := sync.OnceFunc(unlock)
	defer release()

	promptly(t, "Check", f.Check)
	promptly(t, "a read", func() error { _, err := f.Pantry(f.mom); return err })
	promptly(t, "Open", func() error { _, err := Open(f.dir); return err })

	wrote := make(chan error, 1)
	go func() { wrote <- f.AddPantry(f.mom, "oil") }()
	select {
	case err := <-wrote:
		t.Fatalf("a write didn't wait for the lock (error %v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	promptly(t, "Check during a write", f.Check) // which now holds mu
	release()
	promptly(t, "the write, once unlocked", func() error { return <-wrote })
}

func TestLockIsReleased(t *testing.T) {
	f := setup(t)
	other := open(t, f.dir)
	wantErr(t, f.write(func() error { return ErrForbidden }), ErrForbidden)
	promptly(t, "a write after an error", func() error { return other.AddPantry(f.mom, "salt") })
	func() {
		defer func() { _ = recover() }()
		_ = f.write(func() error { panic("oops") })
	}()
	promptly(t, "a write after a panic", func() error { return other.AddPantry(f.mom, "oil") })
	promptly(t, "a write by the one that panicked", func() error { return f.AddPantry(f.mom, "rice") })
}

func TestNoWriteWithoutLock(t *testing.T) {
	f := setup(t)
	path := filepath.Join(f.dir, lockFile)
	check(t, os.Remove(path))
	check(t, os.Mkdir(path, 0o700)) // can't be opened for writing
	ran := false
	var pe *os.PathError
	if err := f.write(func() error { ran = true; return nil }); !errors.As(err, &pe) || ran {
		t.Errorf("wrote without the lock: ran %v, error %v", ran, err)
	}
	// Recipes that need an ID don't get one, but others can still be read.
	name := f.path(f.box, "soup.json")
	check(t, os.WriteFile(name, []byte(`{"title":"Soup"}`), 0o600))
	check(t, f.rescan())
	if b, err := os.ReadFile(name); err != nil || strings.Contains(string(b), `"id"`) {
		t.Errorf("saved an ID without the lock: %s, %v", b, err)
	}
}

// rescan is a read that doesn't rely on the cache.
func (s *Store) rescan() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scan(true)
}

func TestTwoProcessesAgreeOnNewIDs(t *testing.T) {
	f := setup(t)
	stores := []*Store{f.Store, open(t, f.dir)}
	const n = 15
	for i := range n {
		check(t, os.WriteFile(f.path(f.box, "soup"+string(rune('a'+i))+".json"), []byte(`{"title":"Soup"}`), 0o600))
	}
	var wg sync.WaitGroup
	for _, s := range stores {
		wg.Go(func() {
			if err := s.rescan(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	ids := map[string]int{}
	for _, s := range stores {
		l, err := s.Recipes(f.kevin, Filter{})
		check(t, err)
		for _, r := range l {
			ids[r.ID]++
		}
	}
	if len(ids) != n || ids[""] != 0 {
		t.Errorf("the two disagree: %v", ids)
	}
}

// A scan can see a recipe in two boxes while another process moves it. That
// must not look like a copy, which would get a new ID.
func TestMoveDuringScan(t *testing.T) {
	f := setup(t)
	id, err := f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Pie"}, nil)
	check(t, err)
	other := open(t, f.dir)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := other.rescan(); err != nil {
				t.Error(err)
				return
			}
		}
	})
	for i := range 400 {
		to := "kevins-recipes"
		if i%2 == 1 {
			to = f.box
		}
		if _, err := f.MoveRecipe(f.kevin, id, to); err != nil {
			t.Errorf("move %d: %v", i, err)
			break
		}
	}
	close(stop)
	wg.Wait()
	check(t, other.rescan()) // the last scan may have missed it on its way
	_, err = other.Recipe(f.kevin, id)
	check(t, err)
}

func TestMigrateInTwoProcesses(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	check(t, os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(`{"users":[{"id":"a1","name":"A","email":"a@example.com"}]}`), 0o600))
	// The other process migrates, and someone signs in, while this one waits.
	first := &Store{dir: dir}
	unlock, err := first.lockFiles()
	check(t, err)
	opened := make(chan error, 1)
	go func() { _, err := Open(dir); opened <- err }()
	time.Sleep(100 * time.Millisecond)
	a, err := first.loadAccounts()
	check(t, err)
	a.AdminID = "a1"
	a.Sessions["new"] = session{"a1", time.Now().Add(time.Hour)}
	check(t, first.saveAccounts(a))
	unlock()
	promptly(t, "Open", func() error { return <-opened })
	a, err = first.loadAccounts()
	check(t, err)
	if len(a.Sessions) != 1 {
		t.Error("the second migration signed everyone out again")
	}
}

func TestLockFileIsNotBackedUp(t *testing.T) {
	f := setup(t)
	files, err := f.BackupFiles()
	check(t, err)
	for name := range files {
		if strings.Contains(name, lockFile) {
			t.Errorf("the backup contains %s", name)
		}
	}
	if !exists(filepath.Join(f.dir, lockFile)) {
		t.Error("the lock file was deleted")
	}
	if _, boxes, recipes, err := f.Counts(); err != nil || boxes != 4 || recipes != 0 {
		t.Errorf("%d boxes, %d recipes, error %v", boxes, recipes, err)
	}
}
