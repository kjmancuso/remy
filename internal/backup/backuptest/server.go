// Package backuptest is a small stand-in for GitHub, for tests: an SSH server
// that runs the real git, and a web server that knows which repositories are
// public.
package backuptest

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"remy/internal/backup"
)

type Server struct {
	Client  *backup.Client
	HostKey ssh.PublicKey
	Addr    string
	Web     string

	t      testing.TB
	dir    string
	mu     sync.Mutex
	keys   map[string]bool // authorized key: may write
	public bool
}

// New starts a server with one empty repository, me/recipes.
func New(t testing.TB) *Server {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	s := &Server{t: t, dir: t.TempDir(), keys: map[string]bool{}}
	s.Git("init", "--quiet", "--bare", "--initial-branch=main", ".")

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	s.HostKey = signer.PublicKey()
	conf := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		write, ok := s.keys[string(k.Marshal())]
		if !ok {
			return nil, io.EOF
		}
		p := &ssh.Permissions{Extensions: map[string]string{}}
		if write {
			p.Extensions["write"] = "yes"
		}
		return p, nil
	}}
	conf.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c, conf)
		}
	}()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.public {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(web.Close)
	s.Addr, s.Web = l.Addr().String(), web.URL
	s.Client = backup.NewClientFor(s.Addr, s.Web, s.HostKey)
	return s
}

// Allow adds a deploy key, in the form shown to the admin.
func (s *Server) Allow(public string, write bool) {
	s.t.Helper()
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(public))
	if err != nil {
		s.t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[string(k.Marshal())] = write
}

func (s *Server) SetPublic(p bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.public = p
}

// Git runs a command in the repository and returns its output.
func (s *Server) Git(args ...string) string {
	s.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "core.quotepath=off", "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = s.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

var command = regexp.MustCompile(`^git-(upload|receive)-pack '/?me/recipes\.git'$`)

func (s *Server) serve(c net.Conn, conf *ssh.ServerConfig) {
	conn, chans, reqs, err := ssh.NewServerConn(c, conf)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			defer ch.Close()
			for r := range reqs {
				if r.Type != "exec" {
					_ = r.Reply(false, nil)
					continue
				}
				var p struct{ Command string }
				_ = ssh.Unmarshal(r.Payload, &p)
				_ = r.Reply(true, nil)
				m := command.FindStringSubmatch(p.Command)
				status := uint32(1)
				switch {
				case m == nil:
					_, _ = io.WriteString(ch.Stderr(), "ERROR: Repository not found.\n")
				case m[1] == "receive" && conn.Permissions.Extensions["write"] == "":
					_, _ = io.WriteString(ch.Stderr(), "ERROR: The key you are authenticating with has been marked as read only.\n")
				default:
					cmd := exec.Command("git", m[1]+"-pack", filepath.Clean(s.dir))
					cmd.Stdout, cmd.Stderr = ch, ch.Stderr()
					in, _ := cmd.StdinPipe()
					go func() { _, _ = io.Copy(in, ch); in.Close() }()
					if cmd.Run() == nil {
						status = 0
					}
				}
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ S uint32 }{status}))
				return
			}
		}()
	}
}
