package updater

import "testing"

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "v1.2.3", 0},
		{"v1.2.4", "v1.2.3", 1},
		{"v1.10.0", "v1.9.9", 1},
		{"v0.9.0", "v1.0.0", -1},
		{"1.0.0", "v1.0.0", 0},
		{"test", "v1.0.0", -1},
	}
	for _, c := range cases {
		if got := CompareSemver(c.a, c.b); got != c.want {
			t.Errorf("CompareSemver(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestLatestSemverTag(t *testing.T) {
	if got := LatestSemverTag([]string{"test", "latest", "v0.2.0", "v0.10.1", "test-20261228-abc"}); got != "v0.10.1" {
		t.Errorf("got %q", got)
	}
	if got := LatestSemverTag([]string{"test", "latest"}); got != "" {
		t.Errorf("got %q want empty", got)
	}
}

func TestPruneHistoryKeepsThree(t *testing.T) {
	entries := []HistoryEntry{
		{Version: "v1", RecordedAt: "2026-01-01T00:00:00Z"},
		{Version: "v2", RecordedAt: "2026-01-02T00:00:00Z"},
		{Version: "v3", RecordedAt: "2026-01-03T00:00:00Z"},
		{Version: "v4", RecordedAt: "2026-01-04T00:00:00Z"},
		{Version: "v4", RecordedAt: "2026-01-05T00:00:00Z"},
	}
	kept, dropped := PruneHistory(entries, 3)
	if len(kept) != 3 || kept[0].Version != "v4" || kept[2].Version != "v2" {
		t.Errorf("kept=%+v", kept)
	}
	if len(dropped) != 1 || dropped[0].Version != "v1" {
		t.Errorf("dropped=%+v", dropped)
	}
}

func TestRollbackTagSanitizes(t *testing.T) {
	if got := RollbackTag("ghcr.io/x/y", "test-abc/def"); got != "ghcr.io/x/y:rollback-test-abc-def" {
		t.Errorf("got %q", got)
	}
}

func TestSplitRef(t *testing.T) {
	repo, tag := splitRef("ghcr.io/rodert/agiadmin-saas-backend:test")
	if repo != "ghcr.io/rodert/agiadmin-saas-backend" || tag != "test" {
		t.Errorf("%q %q", repo, tag)
	}
	repo, tag = splitRef("ghcr.io/rodert/agiadmin-saas-backend")
	if tag != "latest" {
		t.Errorf("%q %q", repo, tag)
	}
}
