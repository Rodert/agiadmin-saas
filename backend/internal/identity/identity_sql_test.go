package identity

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Regression test for the 2026-12-28 login bug: the session INSERT...SELECT
// had one placeholder too many (7 columns, 8 values), so MySQL rejected
// every ordinary-user login with Error 1136 while registration succeeded.
// This test runs without a database and fails if the column count and the
// SELECT value count drift apart again.
func TestLoginSessionInsertColumnCount(t *testing.T) {
	src, err := os.ReadFile("identity.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile("(?s)INSERT INTO auth_session \\(([^)]+)\\)\\s*SELECT (.+?) FROM user")
	m := re.FindSubmatch(src)
	if m == nil {
		t.Fatal("login session INSERT...SELECT not found")
	}
	columns := strings.Split(string(m[1]), ",")
	values := strings.Split(string(m[2]), ",")
	if len(columns) != len(values) {
		t.Fatalf("auth_session insert: %d columns but %d select values (%s)", len(columns), len(values), m[2])
	}
}
