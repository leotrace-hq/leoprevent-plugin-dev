package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leotrace-hq/leoprevent-plugin/client/internal/agent/claude"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/outcome"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/review"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/scratch"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/vcs"
	"github.com/leotrace-hq/leoprevent-plugin/limits"
	"github.com/leotrace-hq/leoprevent-plugin/wire"
)

const testPullRequest = "https://github.com/acme/app/pull/7"

type pullRequestTurns struct {
	t          *testing.T
	dir        string
	session    string
	transcript string
}

func newPullRequestTurns(
	t *testing.T,
	surface string,
) *pullRequestTurns {
	t.Helper()
	t.Cleanup(scratch.SetUserCacheDirForTest(t.TempDir()))
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", surface)
	withLicense(t, "")
	base := t.TempDir()
	p := &pullRequestTurns{
		t:          t,
		dir:        filepath.Join(base, "work"),
		session:    "pull-request-" + strings.ReplaceAll(t.Name(), "/", "-"),
		transcript: filepath.Join(base, "transcript.jsonl"),
	}
	remote := filepath.Join(base, "acme", "app.git")
	for _, args := range [][]string{{"init", "-q", "--bare", "-b", "main", remote}, {"init", "-q", "-b", "main", p.dir}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	p.git("remote", "add", "origin", remote)
	p.write("app.py", "import os\n")
	p.push("main")
	p.git("checkout", "-q", "-b", "feat")
	p.startTurn()
	return p
}

func (p *pullRequestTurns) git(
	args ...string,
) {
	p.t.Helper()
	c := exec.Command("git", append([]string{"-C", p.dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		p.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (p *pullRequestTurns) write(
	name string,
	body string,
) {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(p.dir, name), []byte(body), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pullRequestTurns) push(
	branch string,
) {
	p.t.Helper()
	p.git("add", ".")
	p.git("commit", "-qm", "change")
	p.git("push", "-q", "-u", "origin", branch)
}

func (p *pullRequestTurns) startTurn() {
	p.t.Helper()
	if err := vcs.CaptureBaseline(p.dir, p.session); err != nil {
		p.t.Fatal(err)
	}
	appendTranscript(p.t, p.transcript, `{"type":"user","message":{"role":"user","content":"please do it"}}`)
}

func (p *pullRequestTurns) openPullRequest() {
	p.t.Helper()
	appendTranscript(p.t, p.transcript,
		fmt.Sprintf(`{"type":"assistant","cwd":%q,"message":{"role":"assistant","content":[{"type":"tool_use","id":"pr1","name":"Bash","input":{"command":"gh pr create --fill"}}]}}`, p.dir),
		fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"pr1","content":%q}]}}`, testPullRequest),
	)
}

func (p *pullRequestTurns) stop(
	r *fakeReviewer,
	rewoken bool,
) string {
	p.t.Helper()
	_, stdout, _ := runWith(claude.New(), r, fmt.Sprintf(`{"stop_hook_active":%v,"hook_event_name":"Stop","session_id":%q,"transcript_path":%q,"cwd":%q}`,
		rewoken, p.session, p.transcript, p.dir))
	return stdout
}

func noticeIn(
	t *testing.T,
	stdout string,
) string {
	t.Helper()
	if stdout == "" {
		return ""
	}
	var out struct {
		SystemMessage string `json:"systemMessage"`
		Decision      string `json:"decision"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("not one JSON object: %q", stdout)
	}
	if out.Decision != "" {
		t.Fatalf("must not block: %s", stdout)
	}
	return out.SystemMessage
}

func injection() *fakeReviewer {
	return &fakeReviewer{
		prompt:         "FIX THIS",
		pending:        &outcome.Pending{ReviewID: "rid-pr", Findings: []wire.Finding{{Rule: "command-injection", Name: "Command injection", Location: "app.py:2"}}},
		snapshotBefore: true,
	}
}

func wantAll(
	t *testing.T,
	got string,
	want ...string,
) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
}

func TestPullRequestSummaryAfterACleanTurn(t *testing.T) {
	// Arrange
	p := newPullRequestTurns(t, "cli")
	p.write("app.py", "import os\nprint(1)\nprint(2)\n")
	p.push("feat")
	p.openPullRequest()

	// Act
	first := noticeIn(t, p.stop(&fakeReviewer{}, false))
	p.startTurn()
	p.openPullRequest()
	second := noticeIn(t, p.stop(&fakeReviewer{}, false))

	// Assert
	wantAll(t, first, "Checked all 2 lines of code in this pull request.", "\nNo open issues.")
	if strings.Contains(second, "pull request summary") {
		t.Errorf("the same pull request must be summarised once, got %s", second)
	}
}

func TestPullRequestSummaryCountsEarlierTurns(t *testing.T) {
	// Arrange
	p := newPullRequestTurns(t, "cli")
	p.write("app.py", "import os\nprint(1)\n")
	earlier := noticeIn(t, p.stop(&fakeReviewer{}, false))
	p.startTurn()
	p.push("feat")
	p.openPullRequest()

	// Act
	got := noticeIn(t, p.stop(&fakeReviewer{}, false))

	// Assert
	if strings.Contains(earlier, "pull request summary") {
		t.Errorf("no pull request was opened yet, got %s", earlier)
	}
	wantAll(t, got, "Checked the 1 line of code in this pull request.", "\nNo open issues.")
}

func TestPullRequestSummaryCountsUnreviewedLines(t *testing.T) {
	// Arrange
	p := newPullRequestTurns(t, "cli")
	p.write("byhand.py", "x = 1\ny = 2\n")
	p.git("add", ".")
	p.git("commit", "-qm", "by hand")
	p.startTurn()
	p.write("app.py", "import os\nprint(1)\n")
	p.push("feat")
	p.openPullRequest()

	// Act
	got := noticeIn(t, p.stop(&fakeReviewer{}, false))

	// Assert
	wantAll(t, got, "Checked 1 of 3 lines", "The other 2 have no LeoPrevent review", "No open issues in the lines checked.")
}

func TestPullRequestSummarySaysNothingWhenTheReviewFailed(t *testing.T) {
	// Arrange
	p := newPullRequestTurns(t, "cli")
	p.write("app.py", "import os\nprint(1)\n")
	p.push("feat")
	p.openPullRequest()

	// Act
	got := p.stop(&fakeReviewer{err: fmt.Errorf("down")}, false)

	// Assert
	if strings.Contains(got, "pull request summary") {
		t.Errorf("nothing was checked, got %s", got)
	}
}

func TestPullRequestSummaryWaitsForTheFix(t *testing.T) {
	cases := []struct {
		name    string
		fix     string
		pushed  bool
		firing  []wire.Finding
		shipErr error
		want    []string
		not     string
	}{
		{name: "fixed and pushed", fix: "import os\nrun_safely(cmd)\n", pushed: true,
			want: []string{"1 issue found and fixed: Command injection (app.py).", "\nNo open issues."}},
		{name: "fixed but not pushed", fix: "import os\nrun_safely(cmd)\n",
			want: []string{"the fix is not in the pull request yet: Command injection (app.py)"}, not: "No open issues"},
		{name: "still firing", fix: "import os\nos.system(cmd + x)\n", pushed: true,
			firing: []wire.Finding{{Rule: "command-injection", Location: "app.py:2"}},
			want:   []string{"1 issue still open at the last check: Command injection (app.py)."}, not: "No open issues"},
		{name: "fix never scored", fix: "import os\nrun_safely(cmd)\n", pushed: true, shipErr: outcome.ErrUnscored,
			want: []string{"1 issue still open at the last check"}, not: "found and fixed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			p := newPullRequestTurns(t, "cli")
			t.Cleanup(func() { outcome.Clear(p.session); _ = outcome.SaveLedger(p.session, nil) })
			p.write("app.py", "import os\nos.system(cmd)\nprint('done')\n")
			p.push("feat")
			p.openPullRequest()
			r := injection()

			// Act
			blocked := p.stop(r, false)
			appendTranscript(t, p.transcript, `{"type":"user","message":{"role":"user","content":"Stop hook feedback:\nLeoPrevent: security review"}}`)
			p.write("app.py", c.fix+"print('done')\n")
			if c.pushed {
				p.push("feat")
			}
			r.prompt, r.pending, r.outcomeStillFiring, r.shipErr = "", nil, c.firing, c.shipErr
			got := noticeIn(t, p.stop(r, true))

			// Assert
			if !strings.Contains(blocked, `"block"`) || strings.Contains(blocked, "pull request summary") {
				t.Errorf("the finding must block alone, got %s", blocked)
			}
			wantAll(t, got, append(c.want, "Checked all 2 lines")...)
			if c.not != "" && strings.Contains(got, c.not) {
				t.Errorf("must not say %q:\n%s", c.not, got)
			}
		})
	}
}

func TestPullRequestSummaryReachesTheDesktopAppOnce(t *testing.T) {
	// Arrange
	p := newPullRequestTurns(t, "claude-desktop")
	p.write("app.py", "import os\nprint(1)\n")
	p.push("feat")
	p.openPullRequest()

	// Act
	first := p.stop(&fakeReviewer{}, false)
	appendTranscript(t, p.transcript, `{"type":"user","message":{"role":"user","content":"Stop hook feedback:\nLeoPrevent"}}`)
	second := p.stop(&fakeReviewer{}, true)

	// Assert
	wantAll(t, first, `"block"`, "pull request summary", "Checked the 1 line of code")
	if strings.Contains(second, "pull request summary") {
		t.Errorf("the relay must not repeat, got %s", second)
	}
}

func TestPullRequestSummaryNeverWakesAnAutomatedRun(t *testing.T) {
	// Arrange
	p := newPullRequestTurns(t, "sdk-cli")
	p.write("app.py", "import os\nprint(1)\n")
	p.push("feat")
	p.openPullRequest()

	// Act
	got := noticeIn(t, p.stop(&fakeReviewer{}, false))

	// Assert
	wantAll(t, got, review.Mark()+" LeoPrevent · pull request summary")
}

func TestSentTextStopsWhereTheClientCutsAFile(t *testing.T) {
	// Arrange
	small, big := "a\nb\n", strings.Repeat("0123456789\n", limits.MaxSingleFileBytes/10)

	// Act
	keptSmall, keptBig := sentText(small), sentText(big)

	// Assert
	if keptSmall != small {
		t.Errorf("got %q", keptSmall)
	}
	if len(keptBig) >= limits.MaxSingleFileBytes || !strings.HasSuffix(keptBig, "9\n") {
		t.Errorf("kept %d bytes", len(keptBig))
	}
}

func TestPullRequestSummaryNeverDescribesAnotherBranch(t *testing.T) {
	cases := []struct {
		name    string
		command string
		shown   bool
	}{
		{"the folder it came from is gone", `cd /nowhere/deleted-copy && gh pr create --fill`, false},
		{"the folder is gone and the branch is another", `cd /nowhere/deleted-copy && gh pr create --fill --head other`, false},
		{"the folder is gone but the branch is this one", `cd /nowhere/deleted-copy && gh pr create --fill --head feat`, true},
		{"it came from this folder", `cd sub && ls && cd .. && gh pr create --fill`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			p := newPullRequestTurns(t, "cli")
			p.write("app.py", "import os\nprint(1)\n")
			p.push("feat")
			appendTranscript(t, p.transcript,
				fmt.Sprintf(`{"type":"assistant","cwd":%q,"message":{"role":"assistant","content":[{"type":"tool_use","id":"pr1","name":"Bash","input":{"command":%q}}]}}`, p.dir, c.command),
				fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"pr1","content":%q}]}}`, testPullRequest),
			)

			// Act
			got := noticeIn(t, p.stop(&fakeReviewer{}, false))

			// Assert
			if shown := strings.Contains(got, "pull request summary"); shown != c.shown {
				t.Errorf("shown %v, want %v:\n%s", shown, c.shown, got)
			}
		})
	}
}
