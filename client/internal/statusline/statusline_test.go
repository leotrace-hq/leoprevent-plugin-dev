package statusline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leotrace-hq/leoprevent-plugin/client/internal/scratch"
	"github.com/leotrace-hq/leoprevent-plugin/wire"
)

func newLine(
	t *testing.T,
	session string,
	now *time.Time,
) *Line {
	t.Helper()
	l := For("https://api.example.com/", session)
	l.now = func() time.Time { return *now }
	return l
}

func isolate(t *testing.T) *time.Time {
	t.Helper()
	t.Cleanup(scratch.SetUserCacheDirForTest(t.TempDir()))
	now := time.Now()
	return &now
}

func TestCountsEachIssueOnceAcrossSessions(t *testing.T) {
	// Arrange
	now := isolate(t)
	first, second := newLine(t, "one", now), newLine(t, "two", now)
	sqli := wire.Finding{Rule: "sqli", Location: "a.go:10"}
	moved := wire.Finding{Rule: "sqli", Location: "a.go:14"}
	xss := wire.Finding{Rule: "xss", Location: "b.go:3"}

	// Act
	first.Reviewed("/repo", []wire.Finding{sqli})
	first.Reviewed("/repo", []wire.Finding{moved})
	second.Reviewed("/repo", []wire.Finding{sqli, moved, xss})

	// Assert
	if got := second.read(); got.Caught != 3 || got.State != On || got.Version != version {
		t.Fatalf("snapshot = %+v, want 3 caught and on", got)
	}
}

func TestCountRestartsTheNextDay(t *testing.T) {
	// Arrange
	now := isolate(t)
	l := newLine(t, "one", now)
	l.Reviewed("/repo", []wire.Finding{{Rule: "sqli", Location: "a.go:10"}})
	ends := l.read().DayEndsMs

	// Act
	*now = now.AddDate(0, 0, 1)
	l.Prompt(true)

	// Assert
	if got := l.read(); got.Caught != 0 || got.State != On {
		t.Fatalf("snapshot = %+v, want 0 caught and on", got)
	}
	if now.UnixMilli() < ends {
		t.Fatalf("day_ends_ms %d is after the next day %d", ends, now.UnixMilli())
	}
}

func TestStateNeverClaimsOnAfterAFailedReview(t *testing.T) {
	// Arrange
	now := isolate(t)
	l := newLine(t, "one", now)

	steps := []struct {
		name string
		act  func()
		want string
	}{
		{"no key", func() { l.Prompt(false) }, SignedOut},
		{"signed in", func() { l.Prompt(true) }, On},
		{"review failed", l.Failed, NotReviewed},
		{"next prompt", func() { l.Prompt(true) }, NotReviewed},
		{"clean review", func() { l.Reviewed("/repo", nil) }, On},
	}
	for _, s := range steps {
		// Act
		s.act()

		// Assert
		if got := l.read().State; got != s.want {
			t.Fatalf("%s: state = %q, want %q", s.name, got, s.want)
		}
	}
}

func TestNothingNamesTheCodeOnDisk(t *testing.T) {
	// Arrange
	now := isolate(t)
	l := newLine(t, "../../escape", now)

	// Act
	l.Reviewed("/secret-repo", []wire.Finding{{Rule: "sqli", Location: "private.go:10"}})

	// Assert
	entries, err := os.ReadDir(scratch.Dir(dirName))
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries = %v, %v, want the count and the snapshot", entries, err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(scratch.Dir(dirName), e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{"secret-repo", "private.go", "sqli"} {
			if strings.Contains(e.Name()+string(data), private) {
				t.Errorf("%s holds %q", e.Name(), private)
			}
		}
	}
}

func TestOldFilesAreRemoved(t *testing.T) {
	// Arrange
	now := isolate(t)
	old := newLine(t, "old", now)
	old.Prompt(true)

	// Act
	*now = now.Add(maxAge + time.Hour)
	newLine(t, "new", now).Prompt(true)

	// Assert
	if _, err := os.Stat(old.sessionPath()); !os.IsNotExist(err) {
		t.Fatalf("old session file still there: %v", err)
	}
}

func TestWithoutASessionNothingIsWritten(t *testing.T) {
	// Arrange
	isolate(t)
	l := For("https://api.example.com", "")

	// Act
	l.Prompt(true)
	l.Reviewed("/repo", nil)
	l.Failed()

	// Assert
	if _, err := os.Stat(scratch.Dir(dirName)); !os.IsNotExist(err) {
		t.Fatalf("status-line dir exists: %v", err)
	}
}
