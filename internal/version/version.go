// Package version says which build of Remy is running, using the Git details
// that Go records in every binary built from a checkout.
package version

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// Current describes the running build, such as "v1.2.0 (c0f1cee, 2026-12-29)".
var Current = current()

func current() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return describe(&debug.BuildInfo{})
	}
	return describe(info)
}

// Go makes up a version like v0.0.0-20261229014619-c0f1cee12345 for commits
// without a tag.
var untagged = regexp.MustCompile(`[-.]\d{14}-[0-9a-f]{12}$`)

func describe(info *debug.BuildInfo) string {
	var commit, date string
	modified := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value[:min(7, len(s.Value))]
		case "vcs.time":
			date, _, _ = strings.Cut(s.Value, "T")
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	tag, _, _ := strings.Cut(info.Main.Version, "+")
	if tag == "(devel)" || untagged.MatchString(tag) {
		tag = ""
	}
	var details []string
	for _, d := range []string{commit, date} {
		if d != "" {
			details = append(details, d)
		}
	}
	if modified {
		details = append(details, "with uncommitted changes")
	}
	detail := strings.Join(details, ", ")
	switch {
	case tag == "" && detail == "":
		return "unknown version"
	case tag == "":
		return detail
	case detail == "":
		return tag
	}
	return tag + " (" + detail + ")"
}
