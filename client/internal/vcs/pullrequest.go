package vcs

import (
	"regexp"
	"strconv"
	"strings"
)

type PullRequestFile struct {
	Path      string
	AddedText string
}

type PullRequestDiff struct {
	Root  string
	Head  string
	Files []PullRequestFile
}

var hunkCountsRE = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@`)

func PullRequest(
	dir string,
	slug string,
	base string,
	head string,
) (PullRequestDiff, bool) {
	root := RepoRoot(dir)
	remote := remoteFor(root, slug)
	if remote == "" {
		return PullRequestDiff{}, false
	}
	out, err := git(root, "symbolic-ref", "--quiet", "--short", "HEAD")
	branch := strings.TrimSpace(out)
	if err != nil || branch == "" || (head != "" && head != branch) {
		return PullRequestDiff{}, false
	}
	if base == "" {
		base = defaultBranch(root)
	}
	if base == "" {
		return PullRequestDiff{}, false
	}
	headCommit := firstCommit(root, branch+"@{push}", "refs/remotes/"+remote+"/"+branch, "HEAD")
	baseCommit := firstCommit(root, "refs/remotes/"+remote+"/"+base, "refs/remotes/origin/"+base, "refs/heads/"+base)
	if headCommit == "" || baseCommit == "" {
		return PullRequestDiff{}, false
	}
	fork, err := git(root, "merge-base", baseCommit, headCommit)
	if err != nil {
		return PullRequestDiff{}, false
	}
	diff, err := git(root, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--unified=0", "-M",
		"--src-prefix=a/", "--dst-prefix=b/", strings.TrimSpace(fork), headCommit)
	if err != nil {
		return PullRequestDiff{}, false
	}
	return PullRequestDiff{Root: root, Head: headCommit, Files: addedByFile(diff)}, true
}

func DiffersFrom(
	root string,
	commit string,
	path string,
) bool {
	out, err := git(root, "diff", "--name-only", commit, "--", ":(top,literal)"+path)
	return err == nil && strings.TrimSpace(out) != ""
}

func remoteFor(
	root string,
	slug string,
) string {
	if root == "" || slug == "" {
		return ""
	}
	out, err := git(root, "config", "--get-regexp", `^remote\..*\.url$`)
	if err != nil {
		return ""
	}
	found := ""
	for _, line := range strings.Split(out, "\n") {
		key, url, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		url = strings.ToLower(strings.TrimSuffix(strings.TrimRight(url, "/"), ".git"))
		want := strings.ToLower(slug)
		if !strings.HasSuffix(url, "/"+want) && !strings.HasSuffix(url, ":"+want) {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url")
		if found == "" || name == "origin" {
			found = name
		}
	}
	return found
}

func firstCommit(
	root string,
	refs ...string,
) string {
	for _, ref := range refs {
		if out, err := git(root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}"); err == nil {
			if id := validBlobID(strings.TrimSpace(out)); id != "" {
				return id
			}
		}
	}
	return ""
}

func addedByFile(
	diff string,
) []PullRequestFile {
	var files []PullRequestFile
	var added strings.Builder
	path := ""
	flush := func() {
		if path != "" && added.Len() > 0 {
			files = append(files, PullRequestFile{Path: path, AddedText: added.String()})
		}
		path = ""
		added.Reset()
	}
	removedLeft, addedLeft := 0, 0
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case removedLeft > 0 && strings.HasPrefix(line, "-"):
			removedLeft--
		case addedLeft > 0 && strings.HasPrefix(line, "+"):
			addedLeft--
			added.WriteString(line[1:])
			added.WriteByte('\n')
		case strings.HasPrefix(line, fileHeaderPrefix):
			flush()
			removedLeft, addedLeft = 0, 0
		case strings.HasPrefix(line, "+++ "):
			path = newPath(line[len("+++ "):])
		default:
			if m := hunkCountsRE.FindStringSubmatch(line); m != nil {
				removedLeft, addedLeft = hunkCount(m[1]), hunkCount(m[2])
			}
		}
	}
	flush()
	return files
}

func hunkCount(
	s string,
) int {
	if s == "" {
		return 1
	}
	n, _ := strconv.Atoi(s)
	return n
}

func newPath(
	header string,
) string {
	header = strings.TrimSuffix(header, "\t")
	if strings.HasPrefix(header, `"`) {
		unquoted, err := strconv.Unquote(header)
		if err != nil {
			return ""
		}
		header = unquoted
	}
	path, ok := strings.CutPrefix(header, "b/")
	if !ok {
		return ""
	}
	return path
}
