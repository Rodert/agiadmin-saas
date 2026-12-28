// Package updater implements the platform one-click update service.
//
// It runs as its own container (same backend image, `updater` command),
// is the only service with the host Docker socket mounted, and only
// performs fixed actions: check GHCR for a newer image, pull it, back
// up MySQL, run migrations, recreate the api/worker/frontend containers
// and health-check them, with rollback to one of the last three kept
// versions. The main api container never sees the Docker socket.
package updater

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var semverRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

// ParseSemver parses v1.2.3 / 1.2.3 into comparable parts.
func ParseSemver(s string) ([3]int, bool) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out, true
}

// CompareSemver returns -1/0/1; non-semver values sort below semver.
func CompareSemver(a, b string) int {
	av, aok := ParseSemver(a)
	bv, bok := ParseSemver(b)
	if aok && bok {
		for i := 0; i < 3; i++ {
			if av[i] != bv[i] {
				if av[i] < bv[i] {
					return -1
				}
				return 1
			}
		}
		return 0
	}
	if aok != bok {
		if aok {
			return 1
		}
		return -1
	}
	return strings.Compare(a, b)
}

// LatestSemverTag picks the highest vX.Y.Z tag, or "" when none exists
// (formal releases have not started yet).
func LatestSemverTag(tags []string) string {
	best := ""
	for _, t := range tags {
		if _, ok := ParseSemver(t); !ok {
			continue
		}
		if best == "" || CompareSemver(t, best) > 0 {
			best = t
		}
	}
	return best
}

// SanitizeTag makes a version safe to embed in a local rollback tag.
func SanitizeTag(version string) string {
	var b strings.Builder
	for _, r := range version {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	s := strings.Trim(b.String(), ".-_")
	if s == "" {
		s = "unknown"
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

// RollbackTag is the local tag keeping a previous version's image.
func RollbackTag(repo, version string) string {
	return fmt.Sprintf("%s:rollback-%s", repo, SanitizeTag(version))
}

// HistoryEntry is one kept version available for rollback.
type HistoryEntry struct {
	Version      string `json:"version"`
	BackendTag   string `json:"backend_tag"`
	FrontendTag  string `json:"frontend_tag"`
	RecordedAt   string `json:"recorded_at"`
	BackupFile   string `json:"backup_file,omitempty"`
}

// PruneHistory keeps the newest `keep` entries (newest first) and
// returns the entries that fall off and whose images may be removed.
func PruneHistory(entries []HistoryEntry, keep int) (kept, dropped []HistoryEntry) {
	sorted := append([]HistoryEntry(nil), entries...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].RecordedAt > sorted[j].RecordedAt })
	seen := map[string]bool{}
	for _, e := range sorted {
		if seen[e.Version] {
			continue
		}
		seen[e.Version] = true
		if len(kept) < keep {
			kept = append(kept, e)
		} else {
			dropped = append(dropped, e)
		}
	}
	return kept, dropped
}
