package store

import (
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	Owner  = "owner"  // everything, including sharing and deleting the box
	Editor = "editor" // add, change and delete recipes
	Viewer = "viewer" // read, cook and copy: everyone without another role
)

// grantable reports whether r is a role that a box can give someone.
func grantable(r string) bool { return r == Owner || r == Editor }

var Colors = []string{"green", "red", "blue", "yellow", "plum", "slate"}

// Box is a collection of recipes. Keeper is whose recipes they are, as plain
// text: that person does not need an account. Every account can read
// every box; Members, which maps an email to a role, says who can change it.
type Box struct {
	Name        string            `json:"name"`
	Keeper      string            `json:"keeper"`
	Description string            `json:"description,omitempty"`
	Color       string            `json:"color"`
	Created     time.Time         `json:"created"`
	Members     map[string]string `json:"members"`

	// Filled in on read.
	ID      string `json:"-"` // folder name
	Role    string `json:"-"` // the acting user's role
	Recipes int    `json:"-"`
	Hidden  bool   `json:"-"` // by the acting user, for themselves
}

func (b Box) CanEdit() bool { return b.Role == Owner || b.Role == Editor }
func (b Box) IsOwner() bool { return b.Role == Owner }

// Label names the box together with whose recipes it holds.
func (b Box) Label() string {
	if b.Keeper == "" {
		return b.Name
	}
	return b.Keeper + ", " + b.Name
}

func (b Box) roleOf(u *User) string {
	if r := b.Members[u.Email]; grantable(r) {
		return r
	}
	return Viewer
}

func (b Box) withMember(email, role string) Box {
	b.Members = maps.Clone(b.Members)
	if b.Members == nil {
		b.Members = map[string]string{}
	}
	b.Members[email] = role
	return b
}

func (b *Box) clean() error {
	b.Name, b.Keeper, b.Description = strings.TrimSpace(b.Name), strings.TrimSpace(b.Keeper), strings.TrimSpace(b.Description)
	if b.Name == "" {
		return Invalid("Give the box a name.")
	}
	if !slices.Contains(Colors, b.Color) {
		b.Color = Colors[0]
	}
	return nil
}

// view is the box as seen by someone with the given role.
func (b *boxDir) view(role string) Box {
	v := b.meta
	v.ID, v.Role, v.Recipes = b.slug, role, 0
	if !slices.Contains(Colors, v.Color) {
		v.Color = Colors[0]
	}
	v.Members = maps.Clone(v.Members)
	for _, r := range b.recipes {
		if r.ok {
			v.Recipes++
		}
	}
	return v
}

// box finds a box. If roles are given, the user must have one of them.
func (s *Store) box(u *User, id string, roles ...string) (*boxDir, error) {
	b := s.boxes[id]
	if b == nil || !b.ok {
		return nil, ErrNotFound
	}
	if len(roles) > 0 && !slices.Contains(roles, b.meta.roleOf(u)) {
		return nil, ErrForbidden
	}
	return b, nil
}

func (s *Store) saveBox(id string, b Box) error {
	return writeJSON(filepath.Join(s.boxPath(id), boxFile), b)
}

func (s *Store) createBox(u *User, b Box) (string, error) {
	if err := b.clean(); err != nil {
		return "", err
	}
	b.Created = time.Now().UTC().Truncate(time.Second)
	b.Members = map[string]string{u.Email: Owner}
	slug := slugify(b.Name, "box")
	slug = freeSlug(filepath.Join(s.dir, "boxes"), slug, "")
	if err := s.forgetHidden(slug); err != nil {
		return "", err
	}
	if err := os.Mkdir(s.boxPath(slug), 0o700); err != nil {
		return "", err
	}
	return slug, s.saveBox(slug, b)
}

func (s *Store) CreateBox(u *User, b Box) (id string, err error) {
	err = s.write(func() error {
		id, err = s.createBox(u, b)
		return err
	})
	return id, err
}

// Boxes lists every box in the order the user put them. Boxes they haven't
// placed come last: first those they can change, then the rest, each oldest
// first.
func (s *Store) Boxes(u *User) (out []Box, err error) {
	place := map[string]int{}
	err = s.read(func() error {
		k, err := s.loadKitchen(u)
		if err != nil {
			return err
		}
		for i, id := range k.Boxes {
			place[id] = i
		}
		for id := range s.boxes {
			if b, err := s.box(u, id); err == nil {
				v := b.view(b.meta.roleOf(u))
				v.Hidden = slices.Contains(k.Hidden, id)
				out = append(out, v)
				if _, ok := place[id]; !ok {
					place[id] = len(k.Boxes)
				}
			}
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Box) int {
		mine := 0
		if a.CanEdit() != b.CanEdit() {
			mine = 1
			if a.CanEdit() {
				mine = -1
			}
		}
		return cmp.Or(cmp.Compare(place[a.ID], place[b.ID]), mine, a.Created.Compare(b.Created), cmp.Compare(a.ID, b.ID))
	})
	return out, err
}

// OrderBoxes sets the order in which this user, and nobody else, sees the boxes.
func (s *Store) OrderBoxes(u *User, ids []string) error {
	return s.editKitchen(u, func(k *kitchen) error {
		// Boxes left out, such as hidden ones, keep their order after the rest.
		ids = slices.Concat(ids, k.Boxes)
		k.Boxes = nil
		for _, id := range ids {
			if s.boxes[id] != nil && !slices.Contains(k.Boxes, id) {
				k.Boxes = append(k.Boxes, id)
			}
		}
		return nil
	})
}

// HideBox leaves a box and its recipes out of the library for this user, and
// nobody else, or brings it back. It can still be opened.
func (s *Store) HideBox(u *User, id string, hide bool) error {
	return s.editKitchen(u, func(k *kitchen) error {
		if _, err := s.box(u, id); err != nil {
			return err
		}
		k.Hidden = slices.DeleteFunc(k.Hidden, func(x string) bool { return x == id || s.boxes[x] == nil })
		if hide {
			k.Hidden = append(k.Hidden, id)
		}
		return nil
	})
}

// forgetHidden makes sure that a new box isn't hidden from those who hid a
// deleted one with the same ID.
func (s *Store) forgetHidden(id string) error {
	a, err := s.loadAccounts()
	if err != nil {
		return err
	}
	for _, u := range a.Users {
		k, err := s.loadKitchen(&u)
		if err != nil || !slices.Contains(k.Hidden, id) {
			continue // a damaged file shouldn't stop others from making boxes
		}
		k.Hidden = slices.DeleteFunc(k.Hidden, func(x string) bool { return x == id })
		if err := writeJSON(s.kitchenPath(&u), k); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Box(u *User, id string) (out Box, err error) {
	err = s.read(func() error {
		b, err := s.box(u, id)
		if err == nil {
			out = b.view(b.meta.roleOf(u))
		}
		return err
	})
	return out, err
}

// UpdateBox changes a box's name, keeper, description and color. Its folder
// keeps its name so that links to it still work.
func (s *Store) UpdateBox(u *User, id string, in Box) error {
	if err := in.clean(); err != nil {
		return err
	}
	return s.write(func() error {
		b, err := s.box(u, id, Owner)
		if err != nil {
			return err
		}
		m := b.meta
		m.Name, m.Keeper, m.Description, m.Color = in.Name, in.Keeper, in.Description, in.Color
		return s.saveBox(id, m)
	})
}

// DeleteBox moves a box to the trash. confirm must be its name.
func (s *Store) DeleteBox(u *User, id, confirm string) error {
	return s.write(func() error {
		b, err := s.box(u, id, Owner)
		if err != nil {
			return err
		}
		if strings.TrimSpace(confirm) != b.meta.Name {
			return Invalid("The name you typed doesn't match, so the box was not deleted.")
		}
		return s.toTrash(s.boxPath(id), trashStamp())
	})
}

type Member struct{ Name, Email, Role string }

// firstBox is the box every new account starts with.
func firstBox(u *User) Box { return Box{Name: u.Name + "'s recipes", Keeper: u.Name} }

// Members lists who can change a box.
func (s *Store) Members(u *User, boxID string) (out []Member, err error) {
	err = s.read(func() error {
		b, err := s.box(u, boxID)
		if err != nil {
			return err
		}
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		for email, role := range b.meta.Members {
			if !grantable(role) {
				continue
			}
			m := Member{email, email, role}
			if acc := a.user(email); acc != nil {
				m.Name = acc.Name
			}
			out = append(out, m)
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Member) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Email, b.Email)) })
	return out, err
}

// SetMember changes a member's role; an empty role removes them. Owners can
// change anyone, everyone can remove themselves, and a box always keeps at
// least one owner.
func (s *Store) SetMember(u *User, boxID, email, role string) error {
	if role != "" && !grantable(role) {
		return Invalid("Unknown role.")
	}
	return s.write(func() error {
		b, err := s.box(u, boxID)
		if err != nil {
			return err
		}
		if b.meta.Members[u.Email] != Owner && !(email == u.Email && role == "") {
			return ErrForbidden
		}
		if _, ok := b.meta.Members[email]; !ok {
			return ErrNotFound
		}
		m := b.meta.withMember(email, role)
		if role == "" {
			delete(m.Members, email)
		}
		if !slices.Contains(slices.Collect(maps.Values(m.Members)), Owner) {
			return Invalid("A box needs at least one owner. Make someone else an owner first.")
		}
		return s.saveBox(boxID, m)
	})
}

// Candidates lists the accounts an owner could still add to a box.
func (s *Store) Candidates(u *User, boxID string) (out []Member, err error) {
	err = s.read(func() error {
		b, err := s.box(u, boxID, Owner)
		if err != nil {
			return err
		}
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		for _, x := range a.Users {
			if b.meta.roleOf(&x) == Viewer {
				out = append(out, Member{Name: x.Name, Email: x.Email})
			}
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Member) int { return cmp.Or(foldCompare(a.Name, b.Name), cmp.Compare(a.Email, b.Email)) })
	return out, err
}

// AddMember lets an existing account change a box.
func (s *Store) AddMember(u *User, boxID, email, role string) error {
	if !grantable(role) {
		return Invalid("Unknown role.")
	}
	return s.write(func() error {
		b, err := s.box(u, boxID, Owner)
		if err != nil {
			return err
		}
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		x := a.user(cleanEmail(email))
		if x == nil {
			return Invalid("Choose a person to add.")
		}
		if b.meta.roleOf(x) != Viewer {
			return Invalid(x.Name + " can already change this box.")
		}
		return s.saveBox(boxID, b.meta.withMember(x.Email, role))
	})
}

// GiveTarget is a box that belongs to other people.
type GiveTarget struct {
	BoxID, BoxName string
	Owners         string // their names
}

// GiveTargets lists the boxes a user could give a recipe to: those they can't
// change themselves.
func (s *Store) GiveTargets(u *User) (out []GiveTarget, err error) {
	err = s.read(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		for id, b := range s.boxes {
			if !b.ok || b.meta.roleOf(u) != Viewer {
				continue
			}
			var names []string
			for email, role := range b.meta.Members {
				if x := a.user(email); role == Owner && x != nil {
					names = append(names, x.Name)
				}
			}
			if len(names) == 0 {
				continue // nobody there to give it to
			}
			slices.SortFunc(names, foldCompare)
			out = append(out, GiveTarget{id, b.meta.Name, strings.Join(names, " and ")})
		}
		return nil
	})
	slices.SortFunc(out, func(a, b GiveTarget) int {
		return cmp.Or(foldCompare(a.Owners, b.Owners), foldCompare(a.BoxName, b.BoxName), cmp.Compare(a.BoxID, b.BoxID))
	})
	return out, err
}
