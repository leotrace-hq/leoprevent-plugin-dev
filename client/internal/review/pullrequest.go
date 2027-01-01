package review

import (
	"strconv"
	"strings"
)

type PullRequestIssue struct {
	Name string
	Path string
}

type PullRequestSummary struct {
	Checked   int
	Unchecked int
	Fixed     []PullRequestIssue
	NotPushed []PullRequestIssue
	Open      []PullRequestIssue
	OlderOpen []PullRequestIssue
}

func PullRequestNotice(
	s PullRequestSummary,
) string {
	if s.Checked == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(Mark() + " LeoPrevent · pull request summary\n")
	total := s.Checked + s.Unchecked
	switch {
	case s.Unchecked > 0:
		b.WriteString("Checked " + strconv.Itoa(s.Checked) + " of " + count(total, "line") + " of code in this pull request. The other " +
			strconv.Itoa(s.Unchecked) + " " + hasOrHave(s.Unchecked) + " no LeoPrevent review on this machine.")
	case total == 1:
		b.WriteString("Checked the 1 line of code in this pull request.")
	default:
		b.WriteString("Checked all " + strconv.Itoa(total) + " lines of code in this pull request.")
	}
	if n := len(s.Fixed); n > 0 {
		b.WriteString("\n" + count(n, "issue") + " found and fixed: " + issueList(s.Fixed) + ".")
	}
	if n := len(s.NotPushed); n > 0 {
		b.WriteString("\n⚠️ " + count(n, "issue") + " fixed, but the fix is not in the pull request yet: " + issueList(s.NotPushed) + ". Commit and push it.")
	}
	if n := len(s.Open); n > 0 {
		b.WriteString("\n⚠️ " + count(n, "issue") + " still open at the last check: " + issueList(s.Open) + ".")
	}
	if n := len(s.OlderOpen); n > 0 {
		b.WriteString("\n" + count(n, "older issue") + " in the same files, not from this change: " + issueList(s.OlderOpen) + ".")
	}
	if len(s.Open)+len(s.OlderOpen)+len(s.NotPushed) == 0 {
		if s.Unchecked > 0 {
			b.WriteString("\nNo open issues in the lines checked.")
		} else {
			b.WriteString("\nNo open issues.")
		}
	}
	return b.String()
}

func hasOrHave(
	n int,
) string {
	if n == 1 {
		return "has"
	}
	return "have"
}

func issueList(
	issues []PullRequestIssue,
) string {
	const most = 3
	var parts []string
	for i, issue := range issues {
		if i == most {
			parts = append(parts, strconv.Itoa(len(issues)-most)+" more")
			break
		}
		part := oneLine(issue.Name)
		if path := oneLine(issue.Path); path != "" {
			part += " (" + path + ")"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func oneLine(
	s string,
) string {
	return stripTicks(strings.Join(strings.Fields(strings.Map(dropControl, s)), " "))
}
