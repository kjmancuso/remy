package store

import "slices"

// A household can shop from one grocery list and pantry. Both stay in the kitchen file of
// whoever shared it: SharedWith there says who may use it, and List in another
// person's file says that they do. Both are needed, so nobody's list changes
// without their say, and removing an account ends its sharing.

// listOwner returns the ID of the person whose grocery list and pantry u uses, and that
// person's kitchen.
func (s *Store) listOwner(u *User) (string, *kitchen, error) {
	k, err := s.loadKitchen(u)
	if err != nil || k.List == "" {
		return u.ID, k, err
	}
	theirs, err := s.loadKitchen(&User{ID: k.List})
	if err != nil {
		return "", nil, err
	}
	if !slices.Contains(theirs.SharedWith, u.ID) {
		return u.ID, k, nil
	}
	return k.List, theirs, nil
}

// editGroceries changes the kitchen that holds the grocery list and pantry u uses.
func (s *Store) editGroceries(u *User, fn func(*kitchen) error) error {
	return s.write(func() error {
		id, k, err := s.listOwner(u)
		if err != nil {
			return err
		}
		if err := fn(k); err != nil {
			return err
		}
		return writeJSON(s.kitchenPath(&User{ID: id}), k)
	})
}

// ListMember is someone a grocery list is shared with.
type ListMember struct {
	Name, Email string
	Joined      bool // or else they have yet to answer
}

// ListSharing says who a user shares a grocery list with.
type ListSharing struct {
	Owner      *Member      // whose list it is, if not the user's own
	Others     []string     // names of everyone else using the same list
	With       []ListMember // who the user's own list is shared with
	Invites    []Member     // who offers the user their list
	Candidates []Member     // who the user could share with
}

func (s *Store) ListSharing(u *User) (out ListSharing, err error) {
	err = s.read(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		mine, k, err := s.listOwner(u)
		if err != nil {
			return err
		}
		for _, x := range a.Users {
			if x.ID == u.ID {
				continue
			}
			m := Member{Name: x.Name, Email: x.Email}
			theirs, err := s.loadKitchen(&x)
			if err != nil {
				continue // a damaged file is that person's problem
			}
			using, _, err := s.listOwner(&x)
			same := err == nil && using == mine
			if same {
				out.Others = append(out.Others, x.Name)
			}
			switch {
			case x.ID == mine:
				out.Owner = &m
			case slices.Contains(theirs.SharedWith, u.ID):
				out.Invites = append(out.Invites, m)
			}
			switch {
			case mine != u.ID:
			case slices.Contains(k.SharedWith, x.ID):
				out.With = append(out.With, ListMember{x.Name, x.Email, same})
			default:
				out.Candidates = append(out.Candidates, m)
			}
		}
		return nil
	})
	return out, err
}

// withPerson runs fn, which changes files, with someone else's account.
func (s *Store) withPerson(u *User, email string, fn func(a *accounts, x *User) error) error {
	return s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		x := a.user(cleanEmail(email))
		if x == nil || x.ID == u.ID {
			return Invalid("Choose a person.")
		}
		return fn(a, x)
	})
}

// ShareList offers the user's grocery list to someone, who can then join it.
func (s *Store) ShareList(u *User, email string) error {
	return s.withPerson(u, email, func(_ *accounts, x *User) error {
		id, k, err := s.listOwner(u)
		if err != nil {
			return err
		}
		if id != u.ID {
			return Invalid("This list belongs to someone else, so only they can share it.")
		}
		if !slices.Contains(k.SharedWith, x.ID) {
			k.SharedWith = append(k.SharedWith, x.ID)
		}
		return writeJSON(s.kitchenPath(u), k)
	})
}

// JoinList makes the user shop from a list that was shared with them. What was
// on their own list moves to it. Their staples are added to the shared pantry, and
// also kept in their own file to go back to if the sharing ends.
func (s *Store) JoinList(u *User, email string) error {
	return s.withPerson(u, email, func(a *accounts, owner *User) error {
		theirs, err := s.loadKitchen(owner)
		if err != nil {
			return err
		}
		if !slices.Contains(theirs.SharedWith, u.ID) {
			return Invalid(owner.Name + " no longer shares their list with you.")
		}
		k, err := s.loadKitchen(u)
		if err != nil {
			return err
		}
		for _, x := range a.Users {
			if x.ID == u.ID || !slices.Contains(k.SharedWith, x.ID) {
				continue
			}
			if id, _, err := s.listOwner(&x); err != nil {
				return err
			} else if id == u.ID {
				return Invalid(x.Name + " is using your list. Stop sharing it before you join another.")
			}
		}
		for _, g := range k.Groceries {
			theirs.addGrocery(g)
		}
		for _, p := range k.Pantry {
			theirs.addStaple(p)
		}
		if err := writeJSON(s.kitchenPath(owner), theirs); err != nil {
			return err
		}
		k.List, k.Groceries, k.SharedWith = owner.ID, nil, nil
		return writeJSON(s.kitchenPath(u), k)
	})
}

// StopSharingList takes the user's list back from someone.
func (s *Store) StopSharingList(u *User, email string) error {
	return s.withPerson(u, email, func(_ *accounts, x *User) error { return s.unshareList(u, x) })
}

// LeaveList turns down someone's list, or goes back from it to the user's own.
func (s *Store) LeaveList(u *User, email string) error {
	return s.withPerson(u, email, func(_ *accounts, x *User) error { return s.unshareList(x, u) })
}

func (s *Store) unshareList(owner, member *User) error {
	// Clear List too, or a later invitation would count as accepted.
	k, err := s.loadKitchen(member)
	if err != nil {
		return err
	}
	if k.List == owner.ID {
		k.List = ""
		if err := writeJSON(s.kitchenPath(member), k); err != nil {
			return err
		}
	}
	if k, err = s.loadKitchen(owner); err != nil {
		return err
	}
	k.SharedWith = slices.DeleteFunc(k.SharedWith, func(id string) bool { return id == member.ID })
	return writeJSON(s.kitchenPath(owner), k)
}
