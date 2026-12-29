// Package backup commits files to a private GitHub repository, signing in with
// a deploy key. It needs neither git nor ssh to be installed.
package backup

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	_ "embed"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage"
	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/crypto/ssh"
)

// Problem is an error whose text is safe and useful to show to the admin.
type Problem string

func (p Problem) Error() string { return string(p) }

// ErrShrink stops a backup that would drop most of what the last one held,
// such as one from a new, empty Remy.
var ErrShrink = Problem("This would remove more than half of the files in the backup, so nothing was sent. If that's what you want, choose “Back up anyway”.")

const (
	folder        = "boxes" // the part of the repository that Remy owns
	defaultBranch = plumbing.ReferenceName("refs/heads/main")
	// Smaller backups may shrink freely.
	shrinkFrom = 10
)

// GitHub's published host keys, from https://api.github.com/meta.
//
//go:embed known_hosts
var knownHosts []byte

// Client talks to GitHub, or to a stand-in during tests.
type Client struct {
	sshAddr  string
	webURL   string
	hostKeys []ssh.PublicKey
	http     *http.Client
}

func NewClient() *Client {
	c := NewClientFor("github.com:22", "https://github.com")
	for rest := knownHosts; ; {
		_, _, key, _, next, err := ssh.ParseKnownHosts(rest)
		if errors.Is(err, io.EOF) {
			return c
		} else if err != nil {
			panic(err)
		}
		c.hostKeys, rest = append(c.hostKeys, key), next
	}
}

// NewClientFor talks to another server, for tests.
func NewClientFor(sshAddr, webURL string, hostKeys ...ssh.PublicKey) *Client {
	return &Client{sshAddr: sshAddr, webURL: webURL, hostKeys: hostKeys, http: &http.Client{Timeout: 20 * time.Second}}
}

var repoRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

// ParseRepo accepts "owner/name" or any of the addresses GitHub shows for a
// repository, and returns "owner/name".
func ParseRepo(s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, p := range []string{"https://", "http://", "ssh://", "git@", "www."} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "github.com/"), "github.com:")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	if name := s[strings.LastIndex(s, "/")+1:]; !repoRE.MatchString(s) || name == "." || name == ".." {
		return "", Problem("Enter the repository as owner/name, such as kevin/recipes.")
	}
	return s, nil
}

// NewKey makes a private key for signing in to one repository.
func NewKey() (string, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(key, "remy-backup")
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(block)), nil
}

// CleanKey checks a private key that was pasted in.
func CleanKey(key string) (string, error) {
	key = strings.TrimSpace(strings.ReplaceAll(key, "\r\n", "\n")) + "\n"
	var locked *ssh.PassphraseMissingError
	if _, err := ssh.ParsePrivateKey([]byte(key)); errors.As(err, &locked) {
		return "", Problem("That key has a passphrase. Use one without, since Remy has nobody to ask for it.")
	} else if err != nil {
		return "", Problem("That isn't a private key. Paste the whole file, including its BEGIN and END lines.")
	}
	return key, nil
}

// PublicKey is the half to add on GitHub.
func PublicKey(key string) (string, error) {
	signer, err := ssh.ParsePrivateKey([]byte(key))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " remy-backup", nil
}

type Result struct {
	Changed int    // files added, changed or removed; 0 if nothing was sent
	Commit  string // the commit that now holds the backup
}

// Run makes the repository's boxes folder match files, whose names are relative
// to it. Anything else in the repository is left alone.
func (c *Client) Run(ctx context.Context, repo, key string, files map[string][]byte, allowShrink bool) (Result, error) {
	if len(files) == 0 {
		return Result{}, Problem("There is nothing to back up.")
	}
	if err := c.checkPrivate(ctx, repo); err != nil {
		return Result{}, err
	}
	signer, err := ssh.ParsePrivateKey([]byte(key))
	if err != nil {
		return Result{}, Problem("The deploy key can't be read. Make a new one.")
	}
	auth := &gitssh.PublicKeys{User: "git", Signer: signer}
	auth.HostKeyCallback = c.checkHost

	store := memory.NewStorage()
	remote := "ssh://git@" + c.sshAddr + "/" + repo + ".git"
	branch := defaultBranch
	var parent *object.Commit
	var root object.Tree
	r, err := git.CloneContext(ctx, store, nil, &git.CloneOptions{URL: remote, Auth: auth, SingleBranch: true, Tags: git.NoTags})
	switch {
	case errors.Is(err, transport.ErrEmptyRemoteRepository):
		store = memory.NewStorage()
		if r, err = git.Init(store, nil); err == nil {
			_, err = r.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{remote}})
		}
		if err != nil {
			return Result{}, err
		}
	case err != nil:
		slog.Warn("backup: can't read the repository", "repo", repo, "err", err)
		return Result{}, explain(err, repo)
	default:
		head, err := r.Head()
		if err != nil {
			return Result{}, err
		}
		branch = head.Name()
		if parent, err = r.CommitObject(head.Hash()); err != nil {
			return Result{}, err
		}
		tree, err := parent.Tree()
		if err != nil {
			return Result{}, err
		}
		root = *tree
	}

	before, err := listFiles(&root)
	if err != nil {
		return Result{}, err
	}
	boxes, after, err := writeFiles(store, files)
	if err != nil {
		return Result{}, err
	}
	changed, removed := compare(before, after)
	if changed == 0 {
		return Result{Commit: parent.Hash.String()}, nil
	}
	if !allowShrink && len(before) >= shrinkFrom && removed > len(before)/2 {
		return Result{}, ErrShrink
	}

	entries := []object.TreeEntry{{Name: folder, Mode: filemode.Dir, Hash: boxes}}
	for _, e := range root.Entries {
		if e.Name != folder {
			entries = append(entries, e)
		}
	}
	tree, err := writeTree(store, entries)
	if err != nil {
		return Result{}, err
	}
	who := object.Signature{Name: "Remy", Email: "remy-backup@localhost", When: time.Now()}
	commit := &object.Commit{Author: who, Committer: who, TreeHash: tree, Message: fmt.Sprintf("Back up recipes (%d files changed)\n", changed)}
	if parent != nil {
		commit.ParentHashes = []plumbing.Hash{parent.Hash}
	}
	hash, err := write(store, commit)
	if err != nil {
		return Result{}, err
	}
	if err := store.SetReference(plumbing.NewHashReference(branch, hash)); err != nil {
		return Result{}, err
	}
	// Without force, so a commit made by someone else meanwhile is never lost.
	spec := config.RefSpec(branch + ":" + branch)
	if err := r.PushContext(ctx, &git.PushOptions{RemoteName: "origin", RemoteURL: remote, Auth: auth, RefSpecs: []config.RefSpec{spec}}); err != nil {
		slog.Warn("backup: can't write to the repository", "repo", repo, "err", err)
		if ctx.Err() != nil {
			return Result{}, explain(err, repo)
		}
		return Result{}, Problem("GitHub let Remy read " + repo + " but not write to it. Check that the deploy key has “Allow write access” ticked.")
	}
	return Result{Changed: changed, Commit: hash.String()}, nil
}

// checkPrivate refuses repositories that anyone can read: boxes hold email
// addresses, and recipes that came from other people.
func (c *Client) checkPrivate(ctx context.Context, repo string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.webURL+"/"+repo+".git/info/refs?service=git-upload-pack", nil)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		slog.Warn("backup: can't check whether the repository is private", "repo", repo, "err", err)
		return Problem("Remy couldn't reach github.com to check that the repository is private.")
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return Problem(repo + " is public. Make it private first: backups include email addresses.")
	case http.StatusUnauthorized, http.StatusNotFound:
		return nil // private, or missing, which signing in will tell
	}
	return Problem("GitHub didn't say whether the repository is private (" + res.Status + "). Try again later.")
}

func (c *Client) checkHost(_ string, _ net.Addr, key ssh.PublicKey) error {
	for _, k := range c.hostKeys {
		if bytes.Equal(k.Marshal(), key.Marshal()) {
			return nil
		}
	}
	return errHostKey
}

var errHostKey = errors.New("unknown host key")

func explain(err error, repo string) error {
	msg := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return Problem("The backup took too long and was stopped.")
	case strings.Contains(msg, errHostKey.Error()):
		return Problem("The server that answered couldn't prove it is GitHub, so nothing was sent.")
	case errors.Is(err, transport.ErrRepositoryNotFound), errors.Is(err, transport.ErrAuthenticationRequired),
		errors.Is(err, transport.ErrAuthorizationFailed), strings.Contains(msg, "unable to authenticate"):
		return Problem("GitHub didn't accept the key for " + repo + ". Check the name, and that the public key below is among its deploy keys.")
	}
	return Problem("Remy couldn't read " + repo + " from GitHub. The details are in the server's log.")
}

func write(s storage.Storer, o object.Object) (plumbing.Hash, error) {
	e := s.NewEncodedObject()
	if err := o.Encode(e); err != nil {
		return plumbing.ZeroHash, err
	}
	return s.SetEncodedObject(e)
}

func writeTree(s storage.Storer, entries []object.TreeEntry) (plumbing.Hash, error) {
	sort.Sort(object.TreeEntrySorter(entries))
	return write(s, &object.Tree{Entries: entries})
}

func writeBlob(s storage.Storer, data []byte) (plumbing.Hash, error) {
	e := s.NewEncodedObject()
	e.SetType(plumbing.BlobObject)
	w, err := e.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := w.Write(data); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := w.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return s.SetEncodedObject(e)
}

// writeFiles stores "box/file" names as a tree of one folder per box, and
// returns it with the hash of every file.
func writeFiles(s storage.Storer, files map[string][]byte) (plumbing.Hash, map[string]plumbing.Hash, error) {
	hashes := map[string]plumbing.Hash{}
	dirs := map[string][]object.TreeEntry{}
	for name, data := range files {
		box, file, ok := strings.Cut(name, "/")
		if !ok || strings.Contains(file, "/") {
			return plumbing.ZeroHash, nil, fmt.Errorf("unexpected file %q", name)
		}
		h, err := writeBlob(s, data)
		if err != nil {
			return plumbing.ZeroHash, nil, err
		}
		hashes[name] = h
		dirs[box] = append(dirs[box], object.TreeEntry{Name: file, Mode: filemode.Regular, Hash: h})
	}
	var boxes []object.TreeEntry
	for box, entries := range dirs {
		h, err := writeTree(s, entries)
		if err != nil {
			return plumbing.ZeroHash, nil, err
		}
		boxes = append(boxes, object.TreeEntry{Name: box, Mode: filemode.Dir, Hash: h})
	}
	h, err := writeTree(s, boxes)
	return h, hashes, err
}

// listFiles returns the hash of every file in the last backup.
func listFiles(root *object.Tree) (map[string]plumbing.Hash, error) {
	out := map[string]plumbing.Hash{}
	if len(root.Entries) == 0 {
		return out, nil
	}
	boxes, err := root.Tree(folder)
	if errors.Is(err, object.ErrDirectoryNotFound) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	err = boxes.Files().ForEach(func(f *object.File) error {
		out[f.Name] = f.Hash
		return nil
	})
	return out, err
}

func compare(before, after map[string]plumbing.Hash) (changed, removed int) {
	for name, h := range after {
		if before[name] != h {
			changed++
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			removed++
		}
	}
	return changed + removed, removed
}
