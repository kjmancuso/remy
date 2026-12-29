package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	SessionTTL = 90 * 24 * time.Hour
	InviteTTL  = 14 * 24 * time.Hour
)

// User is someone who can sign in. Boxes refer to users by email, so that
// _box.json can be read and edited by hand.
type User struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	PasswordHash string `json:"password_hash"`
}

type session struct {
	Email   string    `json:"email"`
	Expires time.Time `json:"expires"`
}

type invite struct {
	Box     string    `json:"box"`
	Role    string    `json:"role"`
	Inviter string    `json:"inviter"`
	Expires time.Time `json:"expires"`
}

// accounts is accounts.json. Sessions and invites are keyed by a hash of their
// token, so the file does not contain anything that can be used to sign in.
type accounts struct {
	Users    []User             `json:"users"`
	Sessions map[string]session `json:"sessions"`
	Invites  map[string]invite  `json:"invites"`
}

func (a *accounts) user(email string) *User {
	for i := range a.Users {
		if a.Users[i].Email == email {
			return &a.Users[i]
		}
	}
	return nil
}

func (s *Store) accountsPath() string { return filepath.Join(s.dir, "accounts.json") }

func (s *Store) loadAccounts() (*accounts, error) {
	a := &accounts{}
	if err := readJSON(s.accountsPath(), a); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if a.Sessions == nil {
		a.Sessions = map[string]session{}
	}
	if a.Invites == nil {
		a.Invites = map[string]invite{}
	}
	return a, nil
}

func (s *Store) saveAccounts(a *accounts) error {
	now := time.Now()
	for k, v := range a.Sessions {
		if now.After(v.Expires) {
			delete(a.Sessions, k)
		}
	}
	for k, v := range a.Invites {
		if now.After(v.Expires) {
			delete(a.Invites, k)
		}
	}
	return writeJSON(s.accountsPath(), a)
}

func cleanEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

// newToken returns a random secret and the hash that is stored in its place.
func newToken() (token, hash string) {
	token = rand.Text()
	return token, hashToken(token)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

var hashCost = bcrypt.DefaultCost // lowered in tests

func hashPassword(pw string) (string, error) {
	if len(pw) < 8 {
		return "", Invalid("Use a password of at least 8 characters.")
	}
	if len(pw) > 72 { // bcrypt's limit
		return "", Invalid("Use a password of at most 72 characters.")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), hashCost)
	return string(h), err
}

func (s *Store) HasUsers() (has bool, err error) {
	err = s.read(func() error {
		a, err := s.loadAccounts()
		if err == nil {
			has = len(a.Users) > 0
		}
		return err
	})
	return has, err
}

func (a *accounts) add(name, email, hash string) (*User, error) {
	u := User{ID: newID(), Name: strings.TrimSpace(name), Email: cleanEmail(email), PasswordHash: hash}
	if u.Name == "" {
		return nil, Invalid("Enter your name.")
	}
	if !strings.Contains(u.Email, "@") {
		return nil, Invalid("Enter a valid email address.")
	}
	if a.user(u.Email) != nil {
		return nil, Invalid("There is already an account with that email. Sign in instead.")
	}
	a.Users = append(a.Users, u)
	return &u, nil
}

// Setup creates the first account and its first box. It fails once any account
// exists; later accounts come from invitations.
func (s *Store) Setup(name, email, password string) (u *User, err error) {
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	err = s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		if len(a.Users) > 0 {
			return ErrForbidden
		}
		if u, err = a.add(name, email, hash); err != nil {
			return err
		}
		if _, err := s.createBox(u, Box{Name: "My recipes", Keeper: u.Name}); err != nil {
			return err
		}
		return s.saveAccounts(a)
	})
	return u, err
}

// dummyHash keeps sign-in timing the same for unknown emails.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("remy"), bcrypt.DefaultCost)

func (s *Store) Authenticate(email, password string) (*User, error) {
	var u *User
	hash := dummyHash
	err := s.read(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		if u = a.user(cleanEmail(email)); u != nil {
			hash = []byte(u.PasswordHash)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || u == nil {
		return nil, Invalid("That email and password don't match.")
	}
	return u, nil
}

// SetPassword changes a password and signs the user out everywhere.
func (s *Store) SetPassword(email, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		u := a.user(cleanEmail(email))
		if u == nil {
			return ErrNotFound
		}
		u.PasswordHash = hash
		for k, v := range a.Sessions {
			if v.Email == u.Email {
				delete(a.Sessions, k)
			}
		}
		return s.saveAccounts(a)
	})
}

func (s *Store) CreateSession(u *User) (string, error) {
	token, hash := newToken()
	return token, s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		a.Sessions[hash] = session{u.Email, time.Now().Add(SessionTTL)}
		return s.saveAccounts(a)
	})
}

func (s *Store) SessionUser(token string) (u *User, err error) {
	err = s.read(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		ses, ok := a.Sessions[hashToken(token)]
		if ok && time.Now().Before(ses.Expires) {
			u = a.user(ses.Email)
		}
		if u == nil {
			return ErrNotFound
		}
		return nil
	})
	return u, err
}

func (s *Store) DeleteSession(token string) error {
	return s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		delete(a.Sessions, hashToken(token))
		return s.saveAccounts(a)
	})
}

// Invite is an invitation as shown to the person holding it.
type Invite struct {
	Box     Box
	Role    string
	Inviter string
}

// CreateInvite returns a single-use token that lets whoever holds it join.
func (s *Store) CreateInvite(u *User, boxID, role string) (string, error) {
	if !validRole(role) {
		return "", Invalid("Unknown role.")
	}
	token, hash := newToken()
	return token, s.write(func() error {
		if _, err := s.box(u, boxID, Owner); err != nil {
			return err
		}
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		a.Invites[hash] = invite{boxID, role, u.Name, time.Now().Add(InviteTTL)}
		return s.saveAccounts(a)
	})
}

func (s *Store) invite(a *accounts, token string) (Invite, error) {
	i, ok := a.Invites[hashToken(token)]
	b := s.boxes[i.Box]
	if !ok || time.Now().After(i.Expires) || b == nil || !b.ok {
		return Invite{}, ErrNotFound
	}
	return Invite{b.view(""), i.Role, i.Inviter}, nil
}

func (s *Store) Invite(token string) (inv Invite, err error) {
	err = s.read(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		inv, err = s.invite(a, token)
		return err
	})
	return inv, err
}

func (s *Store) accept(a *accounts, token string, u *User) (Invite, error) {
	inv, err := s.invite(a, token)
	if err != nil {
		return inv, err
	}
	// An existing member keeps their role: an invite must not demote an owner.
	meta := s.boxes[inv.Box.ID].meta
	if _, member := meta.Members[u.Email]; member {
		return inv, nil
	}
	if err := s.saveBox(inv.Box.ID, meta.withMember(u.Email, inv.Role)); err != nil {
		return inv, err
	}
	delete(a.Invites, hashToken(token))
	return inv, nil
}

func (s *Store) AcceptInvite(token string, u *User) (inv Invite, err error) {
	err = s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		if inv, err = s.accept(a, token, u); err != nil {
			return err
		}
		return s.saveAccounts(a)
	})
	return inv, err
}

// SignUpWithInvite creates an account, gives it a box of its own, and joins
// the box it was invited to.
func (s *Store) SignUpWithInvite(token, name, email, password string) (u *User, inv Invite, err error) {
	hash, err := hashPassword(password)
	if err != nil {
		return nil, inv, err
	}
	err = s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		if u, err = a.add(name, email, hash); err != nil {
			return err
		}
		if inv, err = s.accept(a, token, u); err != nil {
			return err
		}
		if _, err := s.createBox(u, Box{Name: "My recipes", Keeper: u.Name}); err != nil {
			return err
		}
		return s.saveAccounts(a)
	})
	return u, inv, err
}
