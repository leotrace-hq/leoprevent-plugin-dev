package vcs

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func pullRequestRepo(
	t *testing.T,
) (string, func(args ...string), func(name, body string)) {
	t.Helper()
	base := t.TempDir()
	remote, dir := filepath.Join(base, "acme", "app.git"), filepath.Join(base, "work")
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	in := func(args ...string) {
		t.Helper()
		run(append([]string{"-C", dir}, args...)...)
	}
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "--bare", "-b", "main", remote)
	run("init", "-q", "-b", "main", dir)
	in("remote", "add", "origin", remote)
	write("app.py", "a = 1\n")
	in("add", "app.py")
	in("commit", "-qm", "init")
	in("push", "-q", "-u", "origin", "main")
	in("checkout", "-q", "-b", "feat")
	return dir, in, write
}

func TestPullRequestReadsThePushedLines(t *testing.T) {
	// Arrange
	dir, git, write := pullRequestRepo(t)
	write("app.py", "a = 1\n++ b\n")
	write("my dir/é.py", "c = 3\n")
	git("add", "app.py", "my dir/é.py")
	git("commit", "-qm", "feat")
	git("push", "-q", "-u", "origin", "feat")
	write("app.py", "a = 1\nlocal = 9\n")
	git("commit", "-qam", "not pushed")

	// Act
	got, ok := PullRequest(dir, "Acme/App", "", "feat")

	// Assert
	if !ok {
		t.Fatal("the pull request must be readable")
	}
	added := map[string]string{}
	for _, f := range got.Files {
		added[f.Path] = f.AddedText
	}
	if len(added) != 2 || added["app.py"] != "++ b\n" || added["my dir/é.py"] != "c = 3\n" {
		t.Errorf("got %q", added)
	}
	if !DiffersFrom(got.Root, got.Head, "app.py") || DiffersFrom(got.Root, got.Head, "my dir/é.py") {
		t.Error("only app.py differs from the pushed head")
	}
}

func TestPullRequestRefusesWhatItCannotPlace(t *testing.T) {
	// Arrange
	dir, git, _ := pullRequestRepo(t)
	git("push", "-q", "-u", "origin", "feat")

	for name, c := range map[string][3]string{
		"another repository": {"acme/other", "", "feat"},
		"a suffix of a name": {"me/app", "", "feat"},
		"another branch":     {"acme/app", "", "other"},
		"an unknown base":    {"acme/app", "nope", "feat"},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			_, ok := PullRequest(dir, c[0], c[1], c[2])

			// Assert
			if ok {
				t.Error("must not answer")
			}
		})
	}
}
