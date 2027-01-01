package transcript

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
)

type PullRequest struct {
	URL  string
	Slug string
	Base string
	Head string
	Dir  string
}

type toolCall struct {
	name string
	text string
	cwd  string
}

var (
	pullRequestURL     = regexp.MustCompile(`https://[\w.-]+(?::\d+)?/([\w.-]+/[\w.-]+)/pull/\d+`)
	pullRequestURLLine = regexp.MustCompile(`(?m)^\s*(https://[\w.-]+(?::\d+)?/[\w.-]+/[\w.-]+/pull/\d+)\s*$`)

	ghCreate    = regexp.MustCompile("(?:^|[\\s;&|(`\"'])gh\\s+pr\\s+(?:create|new)\\b")
	restPulls   = regexp.MustCompile(`repos/[^\s"'\\]+/pulls(?:[\s"'\\]|$)`)
	restTitle   = regexp.MustCompile(`\btitle=|\\?"title\\?"\s*:|--input\b`)
	restNotPost = regexp.MustCompile(`(?:-X|--method)[\s=]*["']?(?:GET|PATCH)\b`)

	ghBase   = regexp.MustCompile(`(?:--base[\s=]+|\s-B\s*)["'\\]*([\w][\w./-]*)`)
	ghHead   = regexp.MustCompile(`(?:--head[\s=]+|\s-H\s*)["'\\]*([\w][\w./:-]*)`)
	restBase = regexp.MustCompile(`(?:\bbase=|\\?"base\\?"\s*:\s*\\?")["'\\]*([\w][\w./-]*)`)
	restHead = regexp.MustCompile(`(?:\bhead=|\\?"head\\?"\s*:\s*\\?")["'\\]*([\w][\w./:-]*)`)

	leadingCd = regexp.MustCompile(`(?:^|["'\n;&]\s*)cd\s+(?:\\?"([^"\\]+)\\?"|'([^']+)'|([^\s"'\\;&|]+))\s*(?:&&|;|\n|\\n)`)
	workdir   = regexp.MustCompile(`\\?"workdir\\?"\s*:\s*\\?"([^"\\]+)`)
)

func ParsePullRequests(
	transcriptPath string,
) ([]PullRequest, error) {
	lines, err := pullRequestLines(transcriptPath)
	if err != nil || lines == nil {
		return nil, err
	}
	start := 0
	for i := len(lines) - 1; i >= 0; i-- {
		var e entry
		if json.Unmarshal(lines[i], &e) == nil && isGenuineUserMessage(e) {
			start = i
			break
		}
	}
	calls := map[string]toolCall{}
	var out []PullRequest
	for _, line := range lines[start:] {
		var e struct {
			Cwd     string `json:"cwd"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		var blocks []struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
		}
		if json.Unmarshal(line, &e) != nil || json.Unmarshal(e.Message.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			switch b.Type {
			case "tool_use":
				calls[b.ID] = toolCall{name: b.Name, text: callText(b.Input), cwd: e.Cwd}
			case "tool_result":
				if pr, ok := openedBy(calls[b.ToolUseID], resultText(b.Content)); ok && !b.IsError {
					out = append(out, pr)
				}
			}
		}
	}
	return out, nil
}

func ParseCodexPullRequests(
	transcriptPath string,
) ([]PullRequest, error) {
	lines, err := pullRequestLines(transcriptPath)
	if err != nil || lines == nil {
		return nil, err
	}
	start := 0
	for i := len(lines) - 1; i >= 0; i-- {
		var e codexEntry
		if json.Unmarshal(lines[i], &e) == nil && e.isGenuineUserMessage() {
			start = i
			break
		}
	}
	calls := map[string]toolCall{}
	var out []PullRequest
	for _, line := range lines[start:] {
		var e struct {
			Type    string `json:"type"`
			Payload struct {
				Type      string          `json:"type"`
				Name      string          `json:"name"`
				CallID    string          `json:"call_id"`
				Input     json.RawMessage `json:"input"`
				Arguments json.RawMessage `json:"arguments"`
				Action    json.RawMessage `json:"action"`
				Output    json.RawMessage `json:"output"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &e) != nil || e.Type != "response_item" || e.Payload.CallID == "" {
			continue
		}
		p := e.Payload
		if len(p.Output) == 0 {
			calls[p.CallID] = toolCall{name: p.Name, text: callText(p.Input) + callText(p.Arguments) + callText(p.Action)}
			continue
		}
		if pr, ok := openedBy(calls[p.CallID], resultText(p.Output)); ok {
			out = append(out, pr)
		}
	}
	return out, nil
}

func pullRequestLines(
	transcriptPath string,
) ([][]byte, error) {
	f, err := openTranscript(transcriptPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	lines, err := readJSONLLines(f)
	if err != nil {
		return nil, err
	}
	for _, line := range lines {
		if strings.Contains(string(line), "/pull/") {
			return lines, nil
		}
	}
	return nil, nil
}

func callText(
	raw json.RawMessage,
) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var shell struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &shell) == nil && shell.Command != "" {
		return shell.Command
	}
	return string(raw)
}

func resultText(
	raw json.RawMessage,
) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var texts []string
		for _, b := range blocks {
			texts = append(texts, b.Text)
		}
		return strings.Join(texts, "\n")
	}
	return string(raw)
}

func openedBy(
	call toolCall,
	result string,
) (PullRequest, bool) {
	base, head := restBase, restHead
	switch {
	case isCreatePullRequestTool(call.name):
	case ghCreate.MatchString(call.text):
		base, head = ghBase, ghHead
	case restPulls.MatchString(call.text) && restTitle.MatchString(call.text) && !restNotPost.MatchString(call.text):
	default:
		return PullRequest{}, false
	}
	if strings.Contains(result, "already exists") {
		return PullRequest{}, false
	}
	url := pullRequestURL.FindString(result)
	if own := pullRequestURLLine.FindAllStringSubmatch(result, -1); len(own) > 0 {
		url = own[len(own)-1][1]
	}
	if url == "" {
		return PullRequest{}, false
	}
	pr := PullRequest{
		URL:  url,
		Slug: pullRequestURL.FindStringSubmatch(url)[1],
		Base: firstGroup(base, call.text),
		Head: firstGroup(head, call.text),
	}
	pr.Dir = openedIn(call)
	if _, branch, forked := strings.Cut(pr.Head, ":"); forked {
		pr.Head = branch
	}
	return pr, true
}

func isCreatePullRequestTool(
	name string,
) bool {
	flat := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(name))
	return strings.HasSuffix(flat, "createpullrequest") || strings.HasSuffix(flat, "pullrequestcreate")
}

func firstGroup(
	re *regexp.Regexp,
	text string,
) string {
	if m := re.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

func openedIn(
	call toolCall,
) string {
	dir := firstGroup(workdir, call.text)
	if dir == "" {
		dir = call.cwd
	}
	before := call.text
	if at := ghCreate.FindStringIndex(before); at != nil {
		before = before[:at[1]]
	}
	before = strings.NewReplacer("&&", "&&;", ";", ";;", "\n", "\n\n").Replace(before)
	for _, m := range leadingCd.FindAllStringSubmatch(before, -1) {
		to := m[1] + m[2] + m[3]
		if filepath.IsAbs(to) {
			dir = to
		} else {
			dir = filepath.Join(dir, to)
		}
	}
	return dir
}
