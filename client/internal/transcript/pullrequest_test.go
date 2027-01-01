package transcript

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writePullRequestTranscript(
	t *testing.T,
	lines ...any,
) string {
	t.Helper()
	var b strings.Builder
	for _, l := range lines {
		raw, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func claudePrompt(
	text string,
) any {
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}}
}

func claudeCall(
	name string,
	input any,
	result any,
	isError bool,
) []any {
	return []any{
		map[string]any{"type": "assistant", "cwd": "/work/app", "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "t1", "name": name, "input": input},
		}}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": result, "is_error": isError},
		}}},
	}
}

func TestParsePullRequests(t *testing.T) {
	const url = "https://github.com/acme/app/pull/7"
	bash := func(command string) any { return map[string]any{"command": command} }
	cases := []struct {
		name    string
		tool    string
		input   any
		result  any
		isError bool
		want    []PullRequest
	}{
		{"gh create", "Bash", bash(`gh pr create --title "x" --body "y"`), url + "\n", false,
			[]PullRequest{{URL: url, Slug: "acme/app", Dir: "/work/app"}}},
		{"gh create after cd with base and head", "Bash", bash(`cd "/work/other repo" && git push && gh pr create --base develop --head me:feat -t x`), "Creating pull request\n\n" + url, false,
			[]PullRequest{{URL: url, Slug: "acme/app", Base: "develop", Head: "feat", Dir: "/work/other repo"}}},
		{"gh create after relative moves", "Bash", bash(`cd web && npm test; cd .. && gh pr create -t x -b "cd /elsewhere && make"`), url, false,
			[]PullRequest{{URL: url, Slug: "acme/app", Dir: "/work/app"}}},
		{"gh create after one move straight after another", "Bash", bash("cd /work/app && cd /tmp/copy; cd sub\ngh pr create --fill"), url, false,
			[]PullRequest{{URL: url, Slug: "acme/app", Dir: "/tmp/copy/sub"}}},
		{"rest create", "Bash", bash(`gh api repos/acme/app/pulls -f title=x -f head=feat -f base=main`), `{"html_url":"` + url + `","number":7}`, false,
			[]PullRequest{{URL: url, Slug: "acme/app", Base: "main", Head: "feat", Dir: "/work/app"}}},
		{"connector", "mcp__github__create_pull_request", map[string]any{"owner": "acme", "repo": "app", "title": "x", "head": "feat", "base": "main"},
			[]any{map[string]any{"type": "text", "text": `{"url":"` + url + `"}`}}, false,
			[]PullRequest{{URL: url, Slug: "acme/app", Base: "main", Head: "feat", Dir: "/work/app"}}},
		{"already exists", "Bash", bash("gh pr create --fill"), "a pull request for branch feat already exists:\n" + url, false, nil},
		{"failed", "Bash", bash("gh pr create --fill"), "error " + url, true, nil},
		{"view", "Bash", bash("gh pr view 7"), url, false, nil},
		{"list over rest", "Bash", bash("gh api repos/acme/app/pulls"), url, false, nil},
		{"rest edit", "Bash", bash("gh api -X PATCH repos/acme/app/pulls/7 -f title=x"), url, false, nil},
		{"push hint", "Bash", bash("git push -u origin feat"), "remote: https://github.com/acme/app/pull/new/feat", false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			path := writePullRequestTranscript(t, append([]any{claudePrompt("open a PR")}, claudeCall(c.tool, c.input, c.result, c.isError)...)...)

			// Act
			got, err := ParsePullRequests(path)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestParsePullRequestsIgnoresAnEarlierTurn(t *testing.T) {
	// Arrange
	lines := append([]any{claudePrompt("open a PR")},
		claudeCall("Bash", map[string]any{"command": "gh pr create --fill"}, "https://github.com/acme/app/pull/7", false)...)
	path := writePullRequestTranscript(t, append(lines, claudePrompt("thanks"))...)

	// Act
	got, err := ParsePullRequests(path)

	// Assert
	if err != nil || len(got) != 0 {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestParseCodexPullRequests(t *testing.T) {
	// Arrange
	item := func(payload map[string]any) any { return map[string]any{"type": "response_item", "payload": payload} }
	path := writePullRequestTranscript(t,
		item(map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "open a PR"}}}),
		item(map[string]any{"type": "function_call", "name": "shell_command", "call_id": "c1",
			"arguments": `{"command":"gh pr create --fill --base main","workdir":"/work/app"}`}),
		item(map[string]any{"type": "function_call_output", "call_id": "c1", "output": "Exit code: 0\nOutput:\nhttps://github.com/acme/app/pull/9\n"}),
	)

	// Act
	got, err := ParseCodexPullRequests(path)

	// Assert
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got[0].URL != "https://github.com/acme/app/pull/9" || got[0].Slug != "acme/app" || got[0].Base != "main" {
		t.Errorf("got %+v", got[0])
	}
	if got[0].Dir != "/work/app" {
		t.Errorf("the call's own working directory must be used, got %q", got[0].Dir)
	}
}
