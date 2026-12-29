package importer

import "syscall"

// NewOpenFetcher can reach this machine, where tests run their servers.
func NewOpenFetcher() *Fetcher {
	return newFetcher(func(string, string, syscall.RawConn) error { return nil })
}
