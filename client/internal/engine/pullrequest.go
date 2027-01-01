package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/leotrace-hq/leoprevent-plugin/client/internal/agent"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/gate"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/notify"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/outcome"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/review"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/reviewlog"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/transcript"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/vcs"
	"github.com/leotrace-hq/leoprevent-plugin/limits"
	"github.com/leotrace-hq/leoprevent-plugin/wire"
)

const (
	pullRequestKey      = "pull_request:"
	distinctiveLineSize = 8
	sentTextMargin      = 8 << 10
)

type pullRequestOpener interface {
	PullRequestsOpened(ev agent.Event) ([]transcript.PullRequest, error)
}

func withPullRequestSummary(
	a agent.Agent,
	ev agent.Event,
	out []byte,
	log *slog.Logger,
) (result []byte) {
	result = out
	opener, ok := a.(pullRequestOpener)
	if !ok || ev.SessionID == "" || ev.TranscriptPath == "" || blocks(out) {
		return out
	}
	defer func() {
		if p := recover(); p != nil {
			log.Error("pull request summary panicked, failing open", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			result = out
		}
	}()
	opened, err := opener.PullRequestsOpened(ev)
	if err != nil {
		log.Info("pull request summary: transcript unreadable", "err", err.Error())
		return out
	}
	var notices []string
	for _, pr := range opened {
		if !notify.FirstThisSession(ev.SessionID, pullRequestKey+pr.URL) {
			continue
		}
		if len(notify.Recorded(ev.SessionID, pullRequestKey+pr.URL)) == 0 {
			log.Info("pull request summary: not shown, it could not be recorded as shown")
			continue
		}
		summary, ok := summarisePullRequest(ev, pr)
		if !ok {
			log.Info("pull request summary: the pull request's lines could not be read here", "url", pr.URL)
			continue
		}
		log.Info("pull request summary", "url", pr.URL, "checked", summary.Checked, "unchecked", summary.Unchecked,
			"fixed", len(summary.Fixed), "not_pushed", len(summary.NotPushed), "open", len(summary.Open), "older_open", len(summary.OlderOpen))
		if notice := review.PullRequestNotice(summary); notice != "" {
			notices = append(notices, notice)
		}
	}
	if len(notices) == 0 {
		return out
	}
	notice := strings.Join(notices, "\n\n")
	if a.Environment(ev).Name == wire.EnvClaudeSDK {
		return attachNotice(a, out, notice, log)
	}
	return deliverForDeveloper(stopTurn{a: a, ev: ev, log: log}, out, notice, notice, "")
}

func blocks(
	out []byte,
) bool {
	if len(bytes.TrimSpace(out)) == 0 {
		return false
	}
	var hook struct {
		Decision string `json:"decision"`
	}
	return json.Unmarshal(out, &hook) != nil || hook.Decision == "block"
}

func summarisePullRequest(
	ev agent.Event,
	pr transcript.PullRequest,
) (review.PullRequestSummary, bool) {
	dirs := []string{ev.Cwd}
	if pr.Dir != "" {
		dir := pr.Dir
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(ev.Cwd, dir)
		}
		if dirs = []string{dir}; pr.Head != "" {
			dirs = append(dirs, ev.Cwd)
		}
	}
	for _, dir := range dirs {
		if diff, ok := vcs.PullRequest(dir, pr.Slug, pr.Base, pr.Head); ok {
			return summariseDiff(diff, reviewlog.Load(vcs.RepoIdentity(diff.Root))), true
		}
	}
	return review.PullRequestSummary{}, false
}

func summariseDiff(
	diff vcs.PullRequestDiff,
	reviews []reviewlog.Review,
) review.PullRequestSummary {
	checked, harmless := map[string]int{}, map[string]int{}
	for _, r := range reviews {
		for _, f := range r.Files {
			for _, h := range f.Checked {
				checked[f.Path+"\x00"+h]++
			}
			for _, h := range f.Harmless {
				harmless[f.Path+"\x00"+h]++
			}
		}
	}
	var s review.PullRequestSummary
	inDiff, distinctive := map[string]bool{}, map[string]bool{}
	for _, f := range codeFiles(diff) {
		inDiff[f.Path] = true
		for _, line := range strings.Split(f.AddedText, "\n") {
			h := reviewlog.HashLine(line)
			if h == "" {
				continue
			}
			k := f.Path + "\x00" + h
			if len(strings.TrimSpace(line)) >= distinctiveLineSize {
				distinctive[k] = true
			}
			switch {
			case checked[k] > 0:
				checked[k]--
				s.Checked++
			case harmless[k] > 0:
				harmless[k]--
			default:
				s.Unchecked++
			}
		}
	}
	addIssues(&s, diff, relatedReviews(reviews, distinctive), inDiff)
	return s
}

func codeFiles(
	diff vcs.PullRequestDiff,
) []vcs.PullRequestFile {
	var changes []transcript.Change
	var out []vcs.PullRequestFile
	for _, f := range diff.Files {
		if gate.IsSecretPath(f.Path) {
			out = append(out, f)
			continue
		}
		changes = append(changes, transcript.Change{FilePath: f.Path, AddedText: f.AddedText, RepoRoot: diff.Root})
	}
	for _, c := range gate.Run(changes) {
		out = append(out, vcs.PullRequestFile{Path: c.FilePath, AddedText: c.AddedText})
	}
	return out
}

func relatedReviews(
	reviews []reviewlog.Review,
	distinctive map[string]bool,
) []reviewlog.Review {
	related := map[string]bool{}
	for _, r := range reviews {
		for _, f := range r.Files {
			for _, h := range f.Checked {
				if distinctive[f.Path+"\x00"+h] {
					related[r.ID] = true
					if r.RewakeOf != "" {
						related[r.RewakeOf] = true
					}
				}
			}
		}
	}
	var out []reviewlog.Review
	for _, r := range reviews {
		if related[r.ID] || (r.RewakeOf != "" && related[r.RewakeOf]) {
			out = append(out, r)
		}
	}
	return out
}

func addIssues(
	s *review.PullRequestSummary,
	diff vcs.PullRequestDiff,
	reviews []reviewlog.Review,
	inDiff map[string]bool,
) {
	type issue struct {
		finding reviewlog.Finding
		open    bool
		fixed   bool
	}
	latest := map[string]*issue{}
	var order []string
	for _, r := range reviews {
		verdict, judged := reviewlog.LoadVerdict(r.ID)
		stillOpen := map[string]bool{}
		for _, o := range verdict.Open {
			stillOpen[o.Rule+"\x00"+fileFromLocation(o.Location)] = true
		}
		for _, f := range r.Findings {
			if !inDiff[f.Path] && !f.Unplaced {
				continue
			}
			k := f.Rule + "\x00" + f.Path
			if latest[k] == nil {
				latest[k] = &issue{}
				order = append(order, k)
			}
			open := !judged || stillOpen[f.Rule+"\x00"+f.Location()]
			latest[k].finding, latest[k].open, latest[k].fixed = f, open, !open && verdict.CodeChanged
		}
	}
	for _, k := range order {
		i := latest[k]
		shown := review.PullRequestIssue{Name: i.finding.Name, Path: i.finding.Path}
		if shown.Name == "" {
			shown.Name = i.finding.Rule
		}
		switch {
		case i.open && i.finding.Preexisting:
			s.OlderOpen = append(s.OlderOpen, shown)
		case i.open:
			s.Open = append(s.Open, shown)
		case i.fixed && vcs.DiffersFrom(diff.Root, diff.Head, i.finding.Path):
			s.NotPushed = append(s.NotPushed, shown)
		case i.fixed:
			s.Fixed = append(s.Fixed, shown)
		}
	}
}

type reviewedTurn struct {
	id         string
	rewakeOf   string
	cwd        string
	changes    []transcript.Change
	reviewable []transcript.Change
	unreviewed []string
	findings   []wire.Finding
}

func recordReviewed(
	t reviewedTurn,
	log *slog.Logger,
) {
	sent, missed := map[string]bool{}, map[string]bool{}
	for _, c := range t.reviewable {
		sent[c.FilePath] = true
	}
	for _, p := range t.unreviewed {
		missed[p] = true
	}
	byRoot := map[string]*reviewlog.Review{}
	at := time.Now()
	forRoot := func(root string) *reviewlog.Review {
		if byRoot[root] == nil {
			byRoot[root] = &reviewlog.Review{ID: t.id, RewakeOf: t.rewakeOf, At: at}
		}
		return byRoot[root]
	}
	changeOf := map[string]transcript.Change{}
	for _, c := range t.changes {
		if c.Virtual || c.Deleted || missed[c.FilePath] || gate.IsSecretPath(c.FilePath) {
			continue
		}
		changeOf[c.FilePath] = c
		f := reviewlog.File{Path: pathInRepo(c)}
		if sent[c.FilePath] {
			f.Checked = reviewlog.HashLines(sentText(c.AddedText))
		} else {
			f.Harmless = reviewlog.HashLines(c.AddedText)
		}
		r := forRoot(repoRootOf(t.cwd, c))
		r.Files = append(r.Files, f)
	}
	for _, f := range t.findings {
		c, ok := changeOf[fileFromLocation(f.Location)]
		if f.Virtual || f.Hardening || isDispute(f.Rule) {
			continue
		}
		if !ok {
			r := forRoot(t.cwd)
			r.Findings = append(r.Findings, reviewlog.Finding{
				Rule: f.Rule, Name: f.Name, Path: fileFromLocation(f.Location), Unplaced: true, Preexisting: f.Preexisting,
			})
			continue
		}
		r := forRoot(repoRootOf(t.cwd, c))
		r.Findings = append(r.Findings, reviewlog.Finding{
			Rule: f.Rule, Name: f.Name, Path: pathInRepo(c), Label: c.RepoDir, Preexisting: f.Preexisting,
		})
	}
	for root, r := range byRoot {
		if err := reviewlog.Save(vcs.RepoIdentity(root), *r); err != nil {
			log.Info("reviewed lines not recorded, a pull request summary will count them as not checked", "err", err.Error())
		}
	}
}

func sentText(
	added string,
) string {
	const most = limits.MaxSingleFileBytes - sentTextMargin
	if len(added) <= most {
		return added
	}
	return added[:strings.LastIndexByte(added[:most], '\n')+1]
}

func recordVerdict(
	reviewID string,
	open []wire.Finding,
	codeChanged bool,
	log *slog.Logger,
) {
	v := reviewlog.Verdict{CodeChanged: codeChanged}
	for _, f := range open {
		v.Open = append(v.Open, reviewlog.StillOpen{Rule: f.Rule, Location: f.Location})
	}
	if err := reviewlog.SaveVerdict(reviewID, v); err != nil {
		log.Info("fix verdict not recorded, a pull request summary will call its findings open", "review_id", reviewID, "err", err.Error())
	}
}

func fixChangedCode(
	p outcome.Pending,
	after []transcript.Change,
) bool {
	return len(fixTurnChanges(p.Before, nil, after)) > 0
}

func repoRootOf(
	cwd string,
	c transcript.Change,
) string {
	if c.RepoRoot != "" {
		return c.RepoRoot
	}
	return cwd
}

func pathInRepo(
	c transcript.Change,
) string {
	if c.RepoDir == "" {
		return c.FilePath
	}
	return strings.TrimPrefix(c.FilePath, c.RepoDir+"/")
}

func isDispute(
	rule string,
) bool {
	for _, d := range wire.ScannerDisputes {
		if strings.HasPrefix(rule, d.Prefix) {
			return true
		}
	}
	return false
}
