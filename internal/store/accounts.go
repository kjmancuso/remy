package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const SessionTTL = 90 * 24 * time.Hour

// User is someone who can sign in. Boxes refer to users by email, so that
// _box.json can be read and edited by hand.
type User struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	PasswordHash string `json:"password_hash"`

	Admin bool `json:"-"` // filled in on read
}

type session struct {
	UserID  string    `json:"user"` // not the email, which a later account could reuse
	Expires time.Time `json:"expires"`
}

// accounts is accounts.json. Sessions are keyed by a hash of their token, so
// the file does not contain anything that can be used to sign in.
type accounts struct {
	AdminID  string             `json:"admin"`
	Users    []User             `json:"users"`
	Sessions map[string]session `json:"sessions"`
}

func (a *accounts) byID(id string) *User {
	for i := range a.Users {
		if a.Users[i].ID == id {
			return &a.Users[i]
		}
	}
	return nil
}

// verified finds the current record of a user whose password was checked
// earlier. It fails if the account or its password has changed since, so that
// a sign-in under way during a password reset can't outlive the reset.
func (a *accounts) verified(u *User) (*User, error) {
	now := a.byID(u.ID)
	if now == nil || now.PasswordHash != u.PasswordHash {
		return nil, Invalid("Your account was changed while you were signing in. Try again.")
	}
	return now, nil
}

func (a *accounts) user(email string) *User {
	for i := range a.Users {
		if a.Users[i].Email == email {
			return &a.Users[i]
		}
	}
	return nil
}

// signOut ends every session of a user.
func (a *accounts) signOut(u *User) {
	for k, v := range a.Sessions {
		if v.UserID == u.ID {
			delete(a.Sessions, k)
		}
	}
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
	if u := a.byID(a.AdminID); u != nil {
		u.Admin = true
	}
	return a, nil
}

// migrateAccounts updates an accounts.json from before the admin was recorded
// and sessions named their user by ID. The first account becomes the admin,
// and everyone has to sign in again.
func (s *Store) migrateAccounts() error {
	old := func() (*accounts, error) {
		a, err := s.loadAccounts()
		if err != nil || len(a.Users) == 0 || a.AdminID != "" {
			return nil, err
		}
		return a, nil
	}
	if a, err := old(); a == nil {
		return err // nothing to do, so don't wait for another process
	}
	unlock, err := s.lockFiles()
	if err != nil {
		return err
	}
	defer unlock()
	a, err := old() // another process may have done it meanwhile
	if a == nil {
		return err
	}
	a.AdminID = a.Users[0].ID
	clear(a.Sessions)
	slog.Info("updating accounts.json from an older version: everyone has to sign in again", "admin", a.Users[0].Email)
	return s.saveAccounts(a)
}

func (s *Store) saveAccounts(a *accounts) error {
	now := time.Now()
	for k, v := range a.Sessions {
		if now.After(v.Expires) {
			delete(a.Sessions, k)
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
// exists; that account is the admin, who creates the others.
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
		if _, err := s.createBox(u, firstBox(u)); err != nil {
			return err
		}
		a.AdminID = u.ID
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

// ChangePassword sets the password of a user returned by Authenticate and signs
// them out everywhere. It returns the user to sign in again with.
func (s *Store) ChangePassword(u *User, password string) (now *User, err error) {
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	err = s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		if now, err = a.verified(u); err != nil {
			return err
		}
		now.PasswordHash = hash
		a.signOut(now)
		return s.saveAccounts(a)
	})
	return now, err
}

// SetPassword changes a password without asking for the old one, for the
// command line. It signs the user out everywhere.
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
		a.signOut(u)
		return s.saveAccounts(a)
	})
}

// CreateSession signs in a user returned by Authenticate, Setup or
// ChangePassword.
func (s *Store) CreateSession(u *User) (string, error) {
	token, hash := newToken()
	return token, s.write(func() error {
		a, err := s.loadAccounts()
		if err != nil {
			return err
		}
		if _, err := a.verified(u); err != nil {
			return err
		}
		a.Sessions[hash] = session{u.ID, time.Now().Add(SessionTTL)}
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
			u = a.byID(ses.UserID)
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
