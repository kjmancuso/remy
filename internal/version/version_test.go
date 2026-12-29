package version

import (
	"runtime/debug"
	"testing"
)

func TestDescribe(t *testing.T) {
	git := func(modified string) []debug.BuildSetting {
		return []debug.BuildSetting{{Key: "vcs.revision", Value: "c0f1cee1234567890"}, {Key: "vcs.time", Value: "2026-12-29T01:46:19Z"}, {Key: "vcs.modified", Value: modified}}
	}
	for _, c := range []struct {
		main     string
		settings []debug.BuildSetting
		want     string
	}{
		{"v1.2.0", git("false"), "v1.2.0 (c0f1cee, 2026-12-29)"},
		{"v0.0.0-20261229014619-c0f1cee12345", git("false"), "c0f1cee, 2026-12-29"},
		{"v1.2.1-0.20261229014619-c0f1cee12345+dirty", git("true"), "c0f1cee, 2026-12-29, with uncommitted changes"},
		{"v1.3.0-beta.1", nil, "v1.3.0-beta.1"},
		{"(devel)", nil, "unknown version"},
		{"", nil, "unknown version"},
	} {
		if got := describe(&debug.BuildInfo{Main: debug.Module{Version: c.main}, Settings: c.settings}); got != c.want {
			t.Errorf("%q: got %q, want %q", c.main, got, c.want)
		}
	}
}
