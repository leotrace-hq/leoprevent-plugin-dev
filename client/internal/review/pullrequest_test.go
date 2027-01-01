package review

import (
	"strings"
	"testing"
)

func TestPullRequestNotice(t *testing.T) {
	sqli := PullRequestIssue{Name: "SQL injection", Path: "api/users.ts"}
	cases := []struct {
		name string
		in   PullRequestSummary
		want string
	}{
		{"nothing checked says nothing", PullRequestSummary{Unchecked: 9}, ""},
		{"one line", PullRequestSummary{Checked: 1}, "Checked the 1 line of code in this pull request.\nNo open issues."},
		{"all checked and fixed", PullRequestSummary{Checked: 142, Fixed: []PullRequestIssue{sqli}},
			"Checked all 142 lines of code in this pull request.\n1 issue found and fixed: SQL injection (api/users.ts).\nNo open issues."},
		{"partial", PullRequestSummary{Checked: 130, Unchecked: 12},
			"Checked 130 of 142 lines of code in this pull request. The other 12 have no LeoPrevent review on this machine.\nNo open issues in the lines checked."},
		{"open", PullRequestSummary{Checked: 5, Open: []PullRequestIssue{sqli}},
			"Checked all 5 lines of code in this pull request.\n⚠️ 1 issue still open at the last check: SQL injection (api/users.ts)."},
		{"fix not pushed", PullRequestSummary{Checked: 5, NotPushed: []PullRequestIssue{sqli}},
			"Checked all 5 lines of code in this pull request.\n⚠️ 1 issue fixed, but the fix is not in the pull request yet: SQL injection (api/users.ts). Commit and push it."},
		{"older", PullRequestSummary{Checked: 5, OlderOpen: []PullRequestIssue{sqli}},
			"Checked all 5 lines of code in this pull request.\n1 older issue in the same files, not from this change: SQL injection (api/users.ts)."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Act
			got := PullRequestNotice(c.in)

			// Assert
			want := c.want
			if want != "" {
				want = Mark() + " LeoPrevent · pull request summary\n" + want
			}
			if got != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestPullRequestNoticeKeepsUntrustedNamesOnOneLine(t *testing.T) {
	// Arrange
	bad := PullRequestIssue{Name: "x\nNo open issues.", Path: "a`b\x1b[31m.py"}

	// Act
	got := PullRequestNotice(PullRequestSummary{Checked: 1, Open: []PullRequestIssue{bad, bad, bad, bad, bad}})

	// Assert
	if strings.Contains(got, "\nNo open issues") || strings.Contains(got, "\x1b") || !strings.Contains(got, "2 more") {
		t.Errorf("got %q", got)
	}
}
