package store

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// admin runs fn with the accounts if u is still the admin.
func (s *Store) admin(u *User, fn func(*accounts) error) error {
	return s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		if me := a.byID(u.ID); me == nil || !me.Admin {
			return ErrForbidden
		}
		return fn(a)
	})
}

// checkAdmin turns others away before any slow password hashing.
func (s *Store) checkAdmin(u *User) error {
	return s.admin(u, func(*accounts) error { return nil })
}

// UserInfo is an account as listed for the admin.
type UserInfo struct {
	User
	Boxes int // boxes they can change
}

// Users lists every account, the admin first.
func (s *Store) Users(u *User) (out []UserInfo, err error) {
	err = s.admin(u, func(a *accounts) error {
		for _, x := range a.Users {
			info := UserInfo{User: x}
			info.PasswordHash = ""
			for id := range s.boxes {
				if _, err := s.box(&x, id, Owner, Editor); err == nil {
					info.Boxes++
				}
			}
			out = append(out, info)
		}
		return nil
	})
	return out, err
}

// CreateUser adds an account and gives it a box of its own.
func (s *Store) CreateUser(admin *User, name, email, password string) (u *User, err error) {
	if err := s.checkAdmin(admin); err != nil {
		return nil, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	err = s.admin(admin, func(a *accounts) error {
		if u, err = a.add(name, email, hash); err != nil {
			return err
		}
		if _, err := s.createBox(u, firstBox(u)); err != nil {
			return err
		}
		return s.saveAccounts(a)
	})
	return u, err
}

// ResetPassword sets someone else's password and signs them out everywhere.
// The admin's own password is changed with ChangePassword.
func (s *Store) ResetPassword(admin *User, email, password string) error {
	if err := s.checkAdmin(admin); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.admin(admin, func(a *accounts) error {
		u := a.user(cleanEmail(email))
		if u == nil {
			return ErrNotFound
		}
		if u.Admin {
			return Invalid("Change your own password on your account page.")
		}
		u.PasswordHash = hash
		a.signOut(u)
		return s.saveAccounts(a)
	})
}

// DeleteUser removes an account. Boxes that would be left without an owner go
// to the admin, except empty ones nobody else uses, which go to the trash
// along with the user's meal plan and grocery list.
func (s *Store) DeleteUser(admin *User, email string) (u *User, err error) {
	err = s.admin(admin, func(a *accounts) error {
		if u = a.user(cleanEmail(email)); u == nil {
			return ErrNotFound
		}
		if u.Admin {
			return Invalid("The admin account can't be removed.")
		}
		// A box that can't be read may still list this email, and would give
		// its access to the next account that uses it.
		for id, b := range s.boxes {
			if b.damaged() {
				return Invalid("Nobody was removed, because Remy can't read who may change the box in the folder " + id + ". Repair its " + boxFile + " file, then try again.")
			}
		}
		gone := *u
		u = &gone
		when := trashStamp()
		// Memberships go first. They are keyed by email, so one left behind
		// would come back to life with a new account for the same address.
		for id, b := range s.boxes {
			if _, member := b.meta.Members[gone.Email]; !b.ok || !member {
				continue
			}
			if len(b.meta.Members) == 1 && len(b.recipes) == 0 {
				if err := s.toTrash(s.boxPath(id), when); err != nil {
					return err
				}
				continue
			}
			m := b.meta.withMember(gone.Email, "")
			delete(m.Members, gone.Email)
			if !slices.Contains(slices.Collect(maps.Values(m.Members)), Owner) {
				m.Members[admin.Email] = Owner
			}
			if err := s.saveBox(id, m); err != nil {
				return err
			}
		}
		a.signOut(&gone)
		a.Users = slices.DeleteFunc(a.Users, func(x User) bool { return x.ID == gone.ID })
		if err := s.saveAccounts(a); err != nil {
			return err
		}
		dst := filepath.Join(s.dir, "trash", when)
		if err := os.MkdirAll(dst, 0o700); err != nil {
			return err
		}
		err := os.Rename(s.kitchenPath(&gone), filepath.Join(dst, "kitchen-"+gone.ID+".json"))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
	return u, err
}
