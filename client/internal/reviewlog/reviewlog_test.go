package reviewlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leotrace-hq/leoprevent-plugin/client/internal/scratch"
)

func TestReviewsAreKeptPerRepositoryInOrder(t *testing.T) {
	// Arrange
	repo, now := t.TempDir(), time.Now()
	for _, r := range []Review{{ID: "late", At: now}, {ID: "early", At: now.Add(-time.Hour)}} {
		if err := Save(repo, r); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	got := Load(repo)

	// Assert
	if len(got) != 2 || got[0].ID != "early" || got[1].ID != "late" {
		t.Errorf("got %+v", got)
	}
	if other := Load(repo + "x"); len(other) != 0 {
		t.Errorf("another repository must have none, got %+v", other)
	}
}

func TestStoredFilesHoldNoSourceAndArePrivate(t *testing.T) {
	// Arrange
	repo := t.TempDir()

	// Act
	err := Save(repo, Review{ID: "r", At: time.Now(), Files: []File{{Path: "a.py", Checked: HashLines("token = 'abc'\n\n")}}})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repoDir(repo), fileName("r"))
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "token") {
		t.Errorf("got %s, %v", raw, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
}

func TestVerdictIsUnknownUntilSaved(t *testing.T) {
	// Arrange
	id := filepath.Base(t.TempDir()) + time.Now().String()

	// Act
	_, before := LoadVerdict(id)
	err := SaveVerdict(id, Verdict{CodeChanged: true})
	v, after := LoadVerdict(id)

	// Assert
	if before || err != nil || !after || !v.CodeChanged {
		t.Errorf("before %v, err %v, after %v, verdict %+v", before, err, after, v)
	}
}

func TestOldRecordsAreSwept(t *testing.T) {
	// Arrange
	repo := t.TempDir()
	if err := Save(repo, Review{ID: "old", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-keepFor - time.Hour)
	if err := os.Chtimes(filepath.Join(repoDir(repo), fileName("old")), old, old); err != nil {
		t.Fatal(err)
	}

	// Act
	err := Save(repo, Review{ID: "new", At: time.Now()})

	// Assert
	if got := Load(repo); err != nil || len(got) != 1 || got[0].ID != "new" {
		t.Errorf("got %+v, %v", got, err)
	}
	if scratch.Dir("reviewed") == "" {
		t.Error("no scratch directory")
	}
}
