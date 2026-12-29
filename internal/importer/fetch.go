// Package importer brings recipes in from web pages and Paprika exports.
package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

// Fetcher downloads pages and pictures that users name by URL. Because the
// request is made by the server, it refuses private addresses: otherwise any
// member could use Remy to read other things on its network.
type Fetcher struct{ client *http.Client }

func NewFetcher() *Fetcher { return newFetcher(checkPublic) }

func newFetcher(check func(network, addr string, _ syscall.RawConn) error) *Fetcher {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: check} // sees the resolved address
	return &Fetcher{&http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 10, IdleConnTimeout: time.Minute},
	}}
}

var errPrivate = errors.New("address is not on the public internet")

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier NAT, also Tailscale
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64
	netip.MustParsePrefix("2002::/16"),    // 6to4
}

func checkPublic(_, addr string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil {
		return err
	}
	ip := ap.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return errPrivate
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return errPrivate
		}
	}
	return nil
}

func (f *Fetcher) get(ctx context.Context, rawURL, accept string, limit int64) ([]byte, *http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, nil, errors.New("enter a full web address, starting with https://")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Remy/1.0; recipe importer)")
	req.Header.Set("Accept", accept)
	res, err := f.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("couldn't reach %s", u.Host)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("%s refused the request (%s)", u.Host, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, nil, fmt.Errorf("couldn't read from %s", u.Host)
	}
	if int64(len(b)) > limit {
		return nil, nil, fmt.Errorf("%s sent too much data", u.Host)
	}
	return b, res, nil
}

// Image downloads a picture.
func (f *Fetcher) Image(ctx context.Context, url string) ([]byte, error) {
	b, _, err := f.get(ctx, url, "image/jpeg,image/png,image/webp,image/*;q=0.5", 20<<20)
	return b, err
}
