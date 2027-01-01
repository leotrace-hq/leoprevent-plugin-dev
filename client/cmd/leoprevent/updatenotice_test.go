package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/leotrace-hq/leoprevent-plugin/buildinfo"
	"github.com/leotrace-hq/leoprevent-plugin/client/internal/update"
)

func TestUpdateNoticeIsHiddenInCloudSessions(t *testing.T) {
	for _, tc := range []struct {
		name, remote, entrypoint string
		want                     bool
	}{
		{"desktop app", "", "claude-desktop", true},
		{"terminal", "", "cli", true},
		{"cloud session", "true", "remote", false},
		{"cloud session from the desktop app", "", "remote_desktop", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			dir, session, _ := baselineRepo(t)
			t.Setenv("LEOPREVENT_LICENSE_KEY", "test")
			t.Setenv("CLAUDE_CODE_REMOTE", tc.remote)
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", tc.entrypoint)
			prev := buildinfo.Version
			buildinfo.Version = "0.2.56"
			t.Cleanup(func() { buildinfo.Version = prev })
			update.RecordLatest("0.2.57")

			// Act
			payload, _ := json.Marshal(map[string]string{"hook_event_name": "UserPromptSubmit", "session_id": session, "cwd": dir, "prompt": "hi"})
			var stdout, stderr bytes.Buffer
			if code := run([]string{"--agent=claude"}, bytes.NewReader(payload), &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			out := stdout.String()

			// Assert
			if got := strings.Contains(out, "npx leotrace"); got != tc.want {
				t.Errorf("notice shown = %v, want %v: %q", got, tc.want, out)
			}
		})
	}
}
