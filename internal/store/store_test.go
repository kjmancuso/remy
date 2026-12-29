package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("got error %v, want %v", got, want)
	}
}

type fixture struct {
	*Store
	kevin, mom, eve *User
	box             string // Grandma's, owned by kevin; mom and eve only read it
}

func TestMain(m *testing.M) {
	hashCost = bcrypt.MinCost
	os.Exit(m.Run())
}

func setup(t *testing.T) fixture {
	t.Parallel()
	s, err := Open(t.TempDir())
	check(t, err)
	f := fixture{Store: s}
	f.kevin, err = s.Setup("Kevin", "Kevin@example.com", "password1")
	check(t, err)
	f.box, err = s.CreateBox(f.kevin, Box{Name: "Grandma's Kitchen", Keeper: "Grandma Rose"})
	check(t, err)
	join := func(name string) *User {
		u, err := s.CreateUser(f.kevin, name, name+"@example.com", "password1")
		check(t, err)
		return u
	}
	f.mom = join("mom")
	f.eve = join("eve")
	return f
}

func (f fixture) path(parts ...string) string {
	return filepath.Join(append([]string{f.dir, "boxes"}, parts...)...)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestLayoutOnDisk(t *testing.T) {
	f := setup(t)
	if f.box != "grandmas-kitchen" {
		t.Errorf("box folder %q", f.box)
	}
	pic := &Photo{[]byte("full"), []byte("thumb")}
	id, err := f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Crème Brûlée", Ingredients: []string{"1 cup cream", " "}}, pic)
	check(t, err)
	id2, err := f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Creme brulee"}, nil)
	check(t, err)
	for _, n := range []string{"_box.json", "creme-brulee.json", "creme-brulee.jpg", "creme-brulee.thumb.jpg", "creme-brulee-2.json"} {
		if !exists(f.path(f.box, n)) {
			t.Errorf("missing %s", n)
		}
	}
	// Renaming a recipe renames its files, photo included.
	r, err := f.Recipe(f.kevin, id)
	check(t, err)
	r.Title = "Custard"
	check(t, f.UpdateRecipe(f.kevin, f.box, r, nil, false))
	p, err := f.Photo(f.kevin, id)
	check(t, err)
	if string(p.Full) != "full" || !exists(f.path(f.box, "custard.json")) || exists(f.path(f.box, "creme-brulee.json")) {
		t.Error("rename didn't carry the files along")
	}
	// Moving to another box.
	check(t, f.UpdateRecipe(f.kevin, "kevins-recipes", r, nil, false))
	if !exists(f.path("kevins-recipes", "custard.jpg")) || exists(f.path(f.box, "custard.json")) {
		t.Error("move didn't carry the files along")
	}
	// Deleting keeps the file in the trash.
	check(t, f.DeleteRecipe(f.kevin, id2))
	if m, _ := filepath.Glob(filepath.Join(f.dir, "trash", "*", f.box, "creme-brulee-2.json")); len(m) != 1 {
		t.Error("deleted recipe isn't in the trash")
	}
	wantErr(t, f.DeleteRecipe(f.kevin, id2), ErrNotFound)
}

func TestHandEdits(t *testing.T) {
	f := setup(t)
	write := func(name, body string) { t.Helper(); check(t, os.WriteFile(f.path(f.box, name), []byte(body), 0o600)) }
	fresh := func() { f.mu.Lock(); f.scanned = time.Time{}; f.mu.Unlock() }
	write("pie.json", `{"title":"Pie","ingredients":["1 crust"]}`)
	write("copy of pie.json", `{"title":"Pie","ingredients":["1 crust"]}`)
	write("broken.json", `{"title":`)
	fresh()
	list, err := f.Recipes(f.kevin, Filter{BoxID: f.box})
	check(t, err)
	if len(list) != 2 || list[0].ID == "" || list[0].ID == list[1].ID {
		t.Fatalf("got %+v", list)
	}
	// IDs survive a restart.
	again, err := Open(f.dir)
	check(t, err)
	_, err = again.Recipe(f.kevin, list[0].ID)
	check(t, err)
	// A change on disk shows up, and an unreadable file is never overwritten.
	write("pie.json", `{"id":"x1","title":"Better pie"}`)
	fresh()
	r, err := f.Recipe(f.kevin, "x1")
	check(t, err)
	if r.Title != "Better pie" {
		t.Errorf("title %q", r.Title)
	}
	_, err = f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Broken"}, nil)
	check(t, err)
	if b, _ := os.ReadFile(f.path(f.box, "broken.json")); string(b) != `{"title":` {
		t.Error("overwrote a file it couldn't read")
	}
}

func TestPermissions(t *testing.T) {
	f := setup(t)
	id, err := f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Pie"}, &Photo{[]byte("f"), []byte("t")})
	check(t, err)
	r, err := f.Recipe(f.mom, id)
	check(t, err)

	// Everyone can read every box, with no membership.
	if r.CanEdit() || r.Box.Role != Viewer {
		t.Errorf("mom's role: %q", r.Box.Role)
	}
	_, err = f.Photo(f.eve, id)
	check(t, err)
	if l, _ := f.Recipes(f.eve, Filter{}); len(l) != 1 {
		t.Errorf("eve sees %d recipes", len(l))
	}
	check(t, f.AddMeal(f.eve, Meal{Date: "2026-01-01", Slot: "Lunch", RecipeID: id}))
	if m, _ := f.Members(f.eve, f.box); len(m) != 1 || m[0].Email != f.kevin.Email {
		t.Errorf("members: %+v", m)
	}

	moms, err := f.Boxes(f.mom)
	check(t, err)
	if len(moms) != 4 || moms[0].ID != "moms-recipes" {
		t.Fatalf("her own box should come first of all four: %+v", moms)
	}
	own := moms[0]
	wantErr(t, f.UpdateRecipe(f.mom, f.box, r, nil, false), ErrForbidden)
	wantErr(t, f.UpdateRecipe(f.mom, own.ID, r, nil, false), ErrForbidden) // moving it out
	wantErr(t, f.DeleteRecipe(f.mom, id), ErrForbidden)
	_, err = f.CreateRecipe(f.mom, f.box, Recipe{Title: "x"}, nil)
	wantErr(t, err, ErrForbidden)
	wantErr(t, f.AddMember(f.mom, f.box, f.eve.Email, Editor), ErrForbidden)
	_, err = f.Candidates(f.mom, f.box)
	wantErr(t, err, ErrForbidden)
	wantErr(t, f.AddMember(f.eve, f.box, f.eve.Email, Owner), ErrForbidden)
	wantErr(t, f.SetMember(f.mom, f.box, f.mom.Email, Owner), ErrForbidden)
	wantErr(t, f.DeleteBox(f.mom, f.box, "Grandma's Kitchen"), ErrForbidden)
	wantErr(t, f.UpdateBox(f.mom, f.box, Box{Name: "Mine"}), ErrForbidden)

	// Viewers can copy, and the copy says where it came from.
	cid, err := f.CopyRecipe(f.mom, id, own.ID)
	check(t, err)
	c, err := f.Recipe(f.mom, cid)
	check(t, err)
	if c.Origin != "Grandma Rose, Grandma's Kitchen" || !c.HasPhoto {
		t.Errorf("copy: %+v", c)
	}
	wantErr(t, f.DeleteRecipe(f.kevin, cid), ErrForbidden) // being admin isn't enough

	// Editors can change recipes, but not the box.
	check(t, f.AddMember(f.kevin, f.box, f.mom.Email, Editor))
	check(t, f.UpdateRecipe(f.mom, f.box, r, nil, false))
	wantErr(t, f.UpdateBox(f.mom, f.box, Box{Name: "Mine"}), ErrForbidden)
	check(t, f.SetMember(f.mom, f.box, f.mom.Email, ""))
	wantErr(t, f.UpdateRecipe(f.mom, f.box, r, nil, false), ErrForbidden)

	var inv Invalid
	if err := f.SetMember(f.kevin, f.box, f.kevin.Email, ""); !errors.As(err, &inv) {
		t.Errorf("last owner could leave: %v", err)
	}
	if err := f.DeleteBox(f.kevin, f.box, "wrong"); !errors.As(err, &inv) {
		t.Errorf("deleted without confirmation: %v", err)
	}
	check(t, f.DeleteBox(f.kevin, f.box, "Grandma's Kitchen"))
	if exists(f.path(f.box)) {
		t.Error("box folder still there")
	}
}

func TestAccounts(t *testing.T) {
	f := setup(t)
	_, err := f.Setup("Eve", "eve2@example.com", "password1")
	wantErr(t, err, ErrForbidden)
	u, err := f.Authenticate(" KEVIN@example.com", "password1")
	check(t, err)
	if _, err := f.Authenticate("kevin@example.com", "nope"); err == nil {
		t.Error("wrong password accepted")
	}
	tok, err := f.CreateSession(u)
	check(t, err)
	_, err = f.SessionUser(tok)
	check(t, err)
	check(t, f.SetPassword("kevin@example.com", "password2"))
	_, err = f.SessionUser(tok)
	wantErr(t, err, ErrNotFound)
	b, _ := os.ReadFile(f.accountsPath())
	if strings.Contains(string(b), tok) {
		t.Error("session token stored in the clear")
	}
	if st, _ := os.Stat(f.accountsPath()); st.Mode().Perm() != 0o600 {
		t.Errorf("accounts.json mode %v", st.Mode())
	}
}

func TestSearchAndKitchen(t *testing.T) {
	f := setup(t)
	id, err := f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Pie", Ingredients: []string{"2 apples"}, Categories: []string{"Dessert", "dessert"}}, nil)
	check(t, err)
	_, err = f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Soup", Rating: 5}, nil)
	check(t, err)
	for q, n := range map[string]int{"APPLE pie": 1, "rose": 2, "apple soup": 0, "%": 0, "": 2} {
		if l, _ := f.Recipes(f.kevin, Filter{Search: q}); len(l) != n {
			t.Errorf("search %q found %d, want %d", q, len(l), n)
		}
	}
	if l, _ := f.Recipes(f.kevin, Filter{Category: "DESSERT"}); len(l) != 1 || len(l[0].Categories) != 1 {
		t.Errorf("category: %+v", l)
	}
	if l, _ := f.Recipes(f.kevin, Filter{Sort: "rating"}); l[0].Title != "Soup" {
		t.Error("rating sort")
	}

	check(t, f.AddGroceries(f.mom, []GroceryLine{{"2 onions, chopped", "Pie"}, {"1 onion", "Soup"}, {"1 lb onions", ""}, {"salt", ""}, {"Salt", ""}}))
	g, err := f.Groceries(f.mom)
	check(t, err)
	if len(g) != 3 {
		t.Fatalf("groceries: %+v", g)
	}
	for _, i := range g {
		if len(i.For) == 2 && i.Quantity != 3 {
			t.Errorf("not summed: %+v", i)
		}
		wantErr(t, f.CheckGrocery(f.kevin, i.ID, true), ErrNotFound) // not his list
	}
	check(t, f.CheckGrocery(f.mom, g[0].ID, true))
	check(t, f.ClearCheckedGroceries(f.mom))
	if g, _ = f.Groceries(f.mom); len(g) != 2 {
		t.Errorf("after clearing: %+v", g)
	}

	check(t, f.AddMeal(f.mom, Meal{Date: "2026-01-05", Slot: "Dinner", RecipeID: id}))
	check(t, f.AddMeal(f.mom, Meal{Date: "2026-01-05", Slot: "Lunch", Title: "Leftovers"}))
	check(t, f.DeleteRecipe(f.kevin, id))
	m, err := f.Meals(f.mom, "2026-01-05", "2026-01-12")
	check(t, err)
	if len(m) != 2 || m[0].Title != "Leftovers" || m[1].Title != "Pie" || m[1].RecipeID != "" {
		t.Errorf("meals: %+v", m)
	}
}

func TestAdmin(t *testing.T) {
	f := setup(t)
	// Only the first account is the admin.
	_, err := f.Users(f.mom)
	wantErr(t, err, ErrForbidden)
	_, err = f.CreateUser(f.mom, "X", "x@example.com", "password1")
	wantErr(t, err, ErrForbidden)
	wantErr(t, f.ResetPassword(f.mom, f.kevin.Email, "password9"), ErrForbidden)
	_, err = f.DeleteUser(f.mom, f.eve.Email)
	wantErr(t, err, ErrForbidden)
	users, err := f.Users(f.kevin)
	check(t, err)
	if len(users) != 3 || !users[0].Admin || users[1].Admin || users[0].PasswordHash != "" {
		t.Errorf("users: %+v", users)
	}
	var inv Invalid
	if _, err := f.DeleteUser(f.kevin, f.kevin.Email); !errors.As(err, &inv) {
		t.Errorf("admin removed: %v", err)
	}
	if _, err := f.CreateUser(f.kevin, "Mom", " MOM@example.com", "password1"); !errors.As(err, &inv) {
		t.Errorf("duplicate email: %v", err)
	}

	tok, err := f.CreateSession(f.mom)
	check(t, err)
	check(t, f.ResetPassword(f.kevin, f.mom.Email, "password9"))
	_, err = f.SessionUser(tok)
	wantErr(t, err, ErrNotFound)
	f.mom, err = f.Authenticate(f.mom.Email, "password9")
	check(t, err)

	// Removing mom keeps her recipes, and her access doesn't outlive her.
	id, err := f.CreateRecipe(f.mom, "moms-recipes", Recipe{Title: "Stew"}, nil)
	check(t, err)
	check(t, f.AddPantry(f.mom, "salt"))
	tok, err = f.CreateSession(f.mom)
	check(t, err)
	_, err = f.DeleteUser(f.kevin, f.mom.Email)
	check(t, err)
	_, err = f.SessionUser(tok)
	wantErr(t, err, ErrNotFound)
	r, err := f.Recipe(f.kevin, id)
	check(t, err)
	if !r.Box.IsOwner() {
		t.Error("the admin should own the box")
	}
	mom2, err := f.CreateUser(f.kevin, "mom", f.mom.Email, "password1")
	check(t, err)
	if b, _ := f.Boxes(mom2); !b[0].CanEdit() || b[0].Recipes != 0 || b[1].CanEdit() {
		t.Errorf("a new account inherited boxes: %+v", b)
	}
	// Eve's box was empty and hers alone.
	_, err = f.DeleteUser(f.kevin, f.eve.Email)
	check(t, err)
	if exists(f.path("eves-recipes")) {
		t.Error("empty box left behind")
	}
	if m, _ := filepath.Glob(filepath.Join(f.dir, "trash", "*", "kitchen-*.json")); len(m) != 1 {
		t.Error("kitchen isn't in the trash")
	}
}

// A sign-in that checked the password just before a reset must not produce a
// session just after it.
func TestSignInDuringReset(t *testing.T) {
	f := setup(t)
	var inv Invalid
	u, err := f.Authenticate(f.mom.Email, "password1")
	check(t, err)
	check(t, f.ResetPassword(f.kevin, f.mom.Email, "password2"))
	if _, err := f.CreateSession(u); !errors.As(err, &inv) {
		t.Errorf("signed in with the old password: %v", err)
	}
	if _, err := f.ChangePassword(u, "password3"); !errors.As(err, &inv) {
		t.Errorf("undid the reset: %v", err)
	}
	_, err = f.Authenticate(f.mom.Email, "password2")
	check(t, err)
}

func TestSessionsDontPassToNewAccount(t *testing.T) {
	f := setup(t)
	tok, err := f.CreateSession(f.mom)
	check(t, err)
	_, err = f.DeleteUser(f.kevin, f.mom.Email)
	check(t, err)
	next, err := f.CreateUser(f.kevin, "Other", f.mom.Email, "password1")
	check(t, err)
	var inv Invalid
	if _, err := f.CreateSession(f.mom); !errors.As(err, &inv) {
		t.Errorf("the deleted account signed in: %v", err)
	}
	// Even a session record that survived belongs to the old ID.
	a, err := f.loadAccounts()
	check(t, err)
	a.Sessions[hashToken(tok)] = session{f.mom.ID, time.Now().Add(time.Hour)}
	check(t, f.saveAccounts(a))
	_, err = f.SessionUser(tok)
	wantErr(t, err, ErrNotFound)
	_, err = f.CreateSession(next)
	check(t, err)
}

func TestDeleteUserWithDamagedBox(t *testing.T) {
	f := setup(t)
	path := f.path("moms-recipes", boxFile)
	good, err := os.ReadFile(path)
	check(t, err)
	check(t, os.WriteFile(path, []byte("{"), 0o600))
	var inv Invalid
	if _, err := f.DeleteUser(f.kevin, f.mom.Email); !errors.As(err, &inv) || !strings.Contains(err.Error(), "moms-recipes") {
		t.Errorf("removed someone whose access couldn't be checked: %v", err)
	}
	_, err = f.Authenticate(f.mom.Email, "password1") // nothing changed
	check(t, err)
	// A folder that isn't a box doesn't get in the way.
	check(t, os.WriteFile(path, good, 0o600))
	check(t, os.Mkdir(f.path("photos"), 0o700))
	_, err = f.DeleteUser(f.kevin, f.mom.Email)
	check(t, err)
}

func TestAdminIsRecorded(t *testing.T) {
	f := setup(t)
	a, err := f.loadAccounts()
	check(t, err)
	a.Users[0], a.Users[1] = a.Users[1], a.Users[0] // as a hand edit might
	check(t, f.saveAccounts(a))
	_, err = f.Users(f.kevin)
	check(t, err)
	_, err = f.Users(f.mom)
	wantErr(t, err, ErrForbidden)
	// Others are turned away before their password is even looked at.
	_, err = f.CreateUser(f.mom, "X", "x@example.com", "short")
	wantErr(t, err, ErrForbidden)
	wantErr(t, f.ResetPassword(f.mom, f.eve.Email, "short"), ErrForbidden)
}

func TestMigrateAccounts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old := `{"users":[{"id":"a1","name":"A","email":"a@example.com"},{"id":"b1","name":"B","email":"b@example.com"}],
		"sessions":{"` + hashToken("tok") + `":{"email":"a@example.com","expires":"2999-01-01T00:00:00Z"}},"invites":{}}`
	check(t, os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(old), 0o600))
	for range 2 { // the second time, there is nothing left to do
		s, err := Open(dir)
		check(t, err)
		_, err = s.SessionUser("tok")
		wantErr(t, err, ErrNotFound)
		a, err := s.loadAccounts()
		check(t, err)
		if a.AdminID != "a1" || !a.Users[0].Admin || a.Users[1].Admin || a.Users[0].Name != "A" {
			t.Errorf("accounts: %+v", a)
		}
	}
}

func TestMoveRecipe(t *testing.T) {
	f := setup(t)
	id, err := f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Pie", Rating: 4}, &Photo{[]byte("f"), []byte("t")})
	check(t, err)
	_, err = f.CreateRecipe(f.kevin, "kevins-recipes", Recipe{Title: "Pie"}, nil) // same file name
	check(t, err)
	from, err := f.MoveRecipe(f.kevin, id, "kevins-recipes")
	check(t, err)
	r, err := f.Recipe(f.kevin, id)
	check(t, err)
	if from != f.box || r.Box.ID != "kevins-recipes" || r.Rating != 4 || !r.HasPhoto || r.Origin != "" ||
		!exists(f.path("kevins-recipes", "pie-2.jpg")) || exists(f.path(f.box, "pie.json")) || exists(f.path(f.box, "pie.jpg")) {
		t.Errorf("from %q: %+v", from, r)
	}
	var inv Invalid
	if _, err := f.MoveRecipe(f.kevin, id, "kevins-recipes"); !errors.As(err, &inv) {
		t.Errorf("moved to where it was: %v", err)
	}
	// Both boxes have to be ones you can change.
	_, err = f.MoveRecipe(f.mom, id, "moms-recipes")
	wantErr(t, err, ErrForbidden)
	_, err = f.MoveRecipe(f.kevin, id, "moms-recipes")
	wantErr(t, err, ErrForbidden)
	_, err = f.MoveRecipe(f.kevin, id, "nowhere")
	wantErr(t, err, ErrNotFound)
}

func TestGiveRecipe(t *testing.T) {
	f := setup(t)
	id, err := f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Pie", Rating: 4}, &Photo{[]byte("f"), []byte("t")})
	check(t, err)
	_, err = f.CreateRecipe(f.mom, "moms-recipes", Recipe{Title: "Pie", Notes: "hers"}, nil) // same file name
	check(t, err)

	// Only what you can change is yours to give, and only to real boxes.
	_, err = f.GiveRecipe(f.eve, id, "moms-recipes")
	wantErr(t, err, ErrForbidden)
	_, err = f.GiveRecipe(f.mom, id, "eves-recipes")
	wantErr(t, err, ErrForbidden)
	_, err = f.GiveRecipe(f.kevin, id, "nowhere")
	wantErr(t, err, ErrNotFound)
	var inv Invalid
	if _, err := f.GiveRecipe(f.kevin, id, "kevins-recipes"); !errors.As(err, &inv) {
		t.Errorf("gave a recipe to himself: %v", err)
	}
	targets, err := f.GiveTargets(f.kevin)
	check(t, err)
	if len(targets) != 2 || targets[0] != (GiveTarget{"eves-recipes", "eve's recipes", "eve"}) || targets[1].Owners != "mom" {
		t.Errorf("targets: %+v", targets)
	}

	check(t, f.AddMeal(f.kevin, Meal{Date: "2026-01-05", Slot: "Dinner", RecipeID: id}))
	from, err := f.GiveRecipe(f.kevin, id, "moms-recipes")
	check(t, err)
	r, err := f.Recipe(f.mom, id)
	check(t, err)
	if from != f.box || r.Box.ID != "moms-recipes" || !r.CanEdit() || r.GivenBy != "Kevin" || r.Rating != 4 || !r.HasPhoto || exists(f.path(f.box, "pie.json")) {
		t.Errorf("from %q: %+v", from, r)
	}
	if l, _ := f.Recipes(f.mom, Filter{BoxID: "moms-recipes"}); len(l) != 2 {
		t.Errorf("her own pie should still be there: %d recipes", len(l))
	}
	// It's hers now.
	wantErr(t, f.UpdateRecipe(f.kevin, "moms-recipes", r, nil, false), ErrForbidden)
	wantErr(t, f.DeleteRecipe(f.kevin, id), ErrForbidden)
	_, err = f.MoveRecipe(f.kevin, id, f.box)
	wantErr(t, err, ErrForbidden)
	if m, _ := f.Meals(f.kevin, "2026-01-05", "2026-01-06"); len(m) != 1 || m[0].RecipeID != id {
		t.Errorf("his meal plan lost it: %+v", m)
	}
	// Editing keeps the note of who gave it; a copy starts afresh.
	r.GivenBy = ""
	check(t, f.UpdateRecipe(f.mom, "moms-recipes", r, nil, false))
	if r, _ = f.Recipe(f.mom, id); r.GivenBy != "Kevin" {
		t.Errorf("given by %q", r.GivenBy)
	}
	cid, err := f.CopyRecipe(f.kevin, id, f.box)
	check(t, err)
	if c, _ := f.Recipe(f.kevin, cid); c.GivenBy != "" {
		t.Errorf("copy given by %q", c.GivenBy)
	}
}

func TestOrderBoxes(t *testing.T) {
	f := setup(t)
	order := func(u *User) string {
		t.Helper()
		boxes, err := f.Boxes(u)
		check(t, err)
		var ids []string
		for _, b := range boxes {
			ids = append(ids, b.ID)
		}
		return strings.Join(ids, " ")
	}
	evesBefore := order(f.eve)

	// Unknown and repeated boxes are ignored, and unplaced ones come last,
	// starting with those she can change.
	check(t, f.OrderBoxes(f.mom, []string{"eves-recipes", "nope", f.box, "eves-recipes"}))
	if got := order(f.mom); got != "eves-recipes grandmas-kitchen moms-recipes kevins-recipes" {
		t.Errorf("mom's order: %s", got)
	}
	if got := order(f.eve); got != evesBefore {
		t.Errorf("eve's order changed to %s", got)
	}

	// The order outlives a deleted box and other changes to the same file.
	check(t, f.DeleteBox(f.kevin, f.box, "Grandma's Kitchen"))
	check(t, f.AddPantry(f.mom, "Salt"))
	if got := order(f.mom); got != "eves-recipes moms-recipes kevins-recipes" {
		t.Errorf("after deleting a box: %s", got)
	}
}

func TestMoveMeal(t *testing.T) {
	f := setup(t)
	check(t, f.AddMeal(f.mom, Meal{Date: "2026-01-06", Slot: "Dinner", Title: "Soup"}))
	m, err := f.Meals(f.mom, "2026-01-05", "2026-01-12")
	check(t, err)
	wantErr(t, f.MoveMeal(f.kevin, m[0].ID, "2026-01-08"), ErrNotFound) // not his plan
	var inv Invalid
	if err := f.MoveMeal(f.mom, m[0].ID, "someday"); !errors.As(err, &inv) {
		t.Errorf("bad date: %v", err)
	}
	check(t, f.MoveMeal(f.mom, m[0].ID, "2026-01-08"))
	m, err = f.Meals(f.mom, "2026-01-05", "2026-01-12")
	check(t, err)
	if len(m) != 1 || m[0].Date != "2026-01-08" || m[0].Slot != "Dinner" {
		t.Errorf("after moving: %+v", m)
	}
}

func TestSharedList(t *testing.T) {
	f := setup(t)
	var inv Invalid
	refused := func(what string, err error) {
		t.Helper()
		if !errors.As(err, &inv) {
			t.Errorf("%s: got error %v", what, err)
		}
	}
	add := func(u *User, text string) {
		t.Helper()
		check(t, f.AddGroceries(u, []GroceryLine{{text, ""}}))
	}
	size := func(u *User, want int) []Grocery {
		t.Helper()
		g, err := f.Groceries(u)
		check(t, err)
		if len(g) != want {
			t.Errorf("%s has %d items, want %d: %+v", u.Name, len(g), want, g)
		}
		return g
	}
	add(f.kevin, "2 onions")
	add(f.mom, "1 onion")
	add(f.mom, "salt")

	refused("joined uninvited", f.JoinList(f.mom, f.kevin.Email))
	refused("shared with himself", f.ShareList(f.kevin, f.kevin.Email))
	check(t, f.ShareList(f.kevin, f.mom.Email))
	size(f.mom, 2) // an offer changes nothing
	size(f.kevin, 1)

	check(t, f.JoinList(f.mom, f.kevin.Email))
	g := size(f.kevin, 2)
	if g[0].Quantity != 3 {
		t.Errorf("onions weren't summed: %+v", g[0])
	}
	check(t, f.CheckGrocery(f.mom, g[0].ID, true))
	if g = size(f.kevin, 2); !g[0].Checked {
		t.Error("Kevin doesn't see what Mom checked off")
	}
	size(f.eve, 0)

	refused("shared someone else's list", f.ShareList(f.mom, f.eve.Email))
	check(t, f.ShareList(f.eve, f.kevin.Email))
	refused("left Mom without her list", f.JoinList(f.kevin, f.eve.Email))
	sh, err := f.ListSharing(f.kevin)
	check(t, err)
	if len(sh.With) != 1 || !sh.With[0].Joined || len(sh.Invites) != 1 || len(sh.Candidates) != 1 || sh.Owner != nil {
		t.Errorf("Kevin's sharing: %+v", sh)
	}

	// Taken back, and offered again: she isn't on it until she says so.
	check(t, f.StopSharingList(f.kevin, f.mom.Email))
	size(f.mom, 0)
	size(f.kevin, 2)
	check(t, f.ShareList(f.kevin, f.mom.Email))
	size(f.mom, 0)

	// When the owner of a list is removed, the others get their own back.
	check(t, f.JoinList(f.kevin, f.eve.Email))
	size(f.eve, 2)
	_, err = f.DeleteUser(f.kevin, f.eve.Email)
	check(t, err)
	add(f.kevin, "milk")
	size(f.kevin, 1)
}

func TestSharedPantry(t *testing.T) {
	f := setup(t)
	pantry := func(u *User, want string) {
		t.Helper()
		p, err := f.Pantry(u)
		check(t, err)
		if got := strings.Join(p, " "); got != want {
			t.Errorf("%s's pantry: %q, want %q", u.Name, got, want)
		}
	}
	check(t, f.AddPantry(f.kevin, "Salt"))
	check(t, f.AddPantry(f.mom, "salt"))
	check(t, f.AddPantry(f.mom, "oil"))
	check(t, f.ShareList(f.kevin, f.mom.Email))
	pantry(f.kevin, "Salt") // an offer changes nothing
	pantry(f.mom, "oil salt")

	check(t, f.JoinList(f.mom, f.kevin.Email))
	pantry(f.kevin, "oil Salt")
	check(t, f.AddPantry(f.mom, "rice"))
	check(t, f.DeletePantry(f.mom, "Salt"))
	pantry(f.kevin, "oil rice")
	pantry(f.mom, "oil rice")
	pantry(f.eve, "")

	// Afterwards the household keeps its pantry and she has her earlier one.
	check(t, f.LeaveList(f.mom, f.kevin.Email))
	pantry(f.kevin, "oil rice")
	pantry(f.mom, "oil salt")
}

func TestHideBox(t *testing.T) {
	f := setup(t)
	_, err := f.CreateRecipe(f.kevin, f.box, Recipe{Title: "Pie", Categories: []string{"Dessert"}}, nil)
	check(t, err)
	sees := func(u *User, filter Filter, want int) {
		t.Helper()
		l, err := f.Recipes(u, filter)
		check(t, err)
		if len(l) != want {
			t.Errorf("%s sees %d recipes with %+v, want %d", u.Name, len(l), filter, want)
		}
	}
	hidden := func(u *User) string {
		t.Helper()
		boxes, err := f.Boxes(u)
		check(t, err)
		var ids []string
		for _, b := range boxes {
			if b.Hidden {
				ids = append(ids, b.ID)
			}
		}
		return strings.Join(ids, " ")
	}
	wantErr(t, f.HideBox(f.mom, "nope", true), ErrNotFound)
	check(t, f.OrderBoxes(f.mom, []string{f.box, "eves-recipes", "moms-recipes", "kevins-recipes"}))
	check(t, f.HideBox(f.mom, f.box, true))
	check(t, f.HideBox(f.mom, f.box, true))
	if hidden(f.mom) != f.box || hidden(f.kevin) != "" {
		t.Errorf("hidden: mom %q, kevin %q", hidden(f.mom), hidden(f.kevin))
	}
	sees(f.mom, Filter{}, 0)
	sees(f.mom, Filter{Search: "pie"}, 0)
	sees(f.mom, Filter{BoxID: f.box}, 1) // when opened
	sees(f.kevin, Filter{}, 1)
	if c, _ := f.Categories(f.mom, ""); len(c) != 0 {
		t.Errorf("categories of a hidden box: %v", c)
	}
	check(t, f.HideBox(f.mom, f.box, false))
	sees(f.mom, Filter{}, 1)

	// A new box that reuses the folder name of a deleted one isn't hidden.
	check(t, f.HideBox(f.mom, f.box, true))
	check(t, f.DeleteBox(f.kevin, f.box, "Grandma's Kitchen"))
	id, err := f.CreateBox(f.kevin, Box{Name: "Grandma's Kitchen"})
	check(t, err)
	if id != f.box || hidden(f.mom) != "" {
		t.Errorf("new box %s, hidden from mom: %q", id, hidden(f.mom))
	}
}
