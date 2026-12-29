package web

import (
	"crypto/rand"
	"io"
	"net/http"
	"sync"
	"time"

	"remy/internal/store"
)

// An iPad or iPhone can't print from a web app on its Home Screen, only from
// Safari, which doesn't share the app's sign-in. A print link lets Safari show
// one recipe for a short while. Links are kept in memory only.
const printLinkTTL = 15 * time.Minute

type printLink struct {
	user    *store.User // who made it, and so sees what they see
	recipe  string
	expires time.Time
}

type printLinks struct {
	mu    sync.Mutex
	links map[string]printLink
}

func (p *printLinks) add(u *store.User, recipe string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for k, l := range p.links {
		if now.After(l.expires) {
			delete(p.links, k)
		}
	}
	if p.links == nil {
		p.links = map[string]printLink{}
	}
	token := rand.Text()
	p.links[token] = printLink{u, recipe, now.Add(printLinkTTL)}
	return token
}

func (p *printLinks) get(token string) (printLink, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	l, ok := p.links[token]
	if !ok || time.Now().After(l.expires) {
		return printLink{}, store.ErrNotFound
	}
	return l, nil
}

// makePrintLink answers with the path of a new print link.
func (s *Server) makePrintLink(w http.ResponseWriter, r *http.Request, u *store.User) error {
	rec, err := s.store.Recipe(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, err = io.WriteString(w, "/print/"+s.prints.add(u, rec.ID))
	return err
}

func (s *Server) printPage(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	w.Header().Set("X-Robots-Tag", "noindex")
	l, err := s.prints.get(r.PathValue("token"))
	if err != nil {
		return err
	}
	rec, err := s.store.Recipe(l.user, l.recipe)
	if err != nil {
		return err
	}
	return s.show(w, r, nil, "print", rec.Title, map[string]any{"R": rec, "Path": "/print/" + r.PathValue("token"),
		"Scale": parseScale(r.URL.Query().Get("scale")), "Scales": scales})
}

func (s *Server) printPhoto(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	l, err := s.prints.get(r.PathValue("token"))
	if err != nil {
		return err
	}
	p, err := s.store.Photo(l.user, l.recipe)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, err = w.Write(p.Full)
	return err
}
