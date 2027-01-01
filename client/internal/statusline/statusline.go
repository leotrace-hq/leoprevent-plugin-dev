package statusline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/leotrace-hq/leoprevent-plugin/client/internal/scratch"
	"github.com/leotrace-hq/leoprevent-plugin/wire"
)

const (
	On          = "on"
	SignedOut   = "signed_out"
	NotReviewed = "not_reviewed"
)

const (
	dirName = "status-line"
	version = 1
	maxAge  = 48 * time.Hour
)

type Snapshot struct {
	Version   int    `json:"v"`
	State     string `json:"state"`
	Caught    int    `json:"caught"`
	DayEndsMs int64  `json:"day_ends_ms"`
}

type Line struct {
	server  string
	session string
	now     func() time.Time
}

var active *Line

func Activate(l *Line) { active = l }

func Current() *Line { return active }

func For(
	serverURL string,
	sessionID string,
) *Line {
	if serverURL == "" || sessionID == "" {
		return nil
	}
	return &Line{
		server:  safeName(strings.TrimRight(serverURL, "/")),
		session: safeName(sessionID),
		now:     time.Now,
	}
}

func (l *Line) Prompt(signedIn bool) {
	if l == nil {
		return
	}
	l.cleanup()
	state := On
	switch prev := l.read(); {
	case !signedIn:
		state = SignedOut
	case prev.State == NotReviewed:
		state = NotReviewed
	}
	l.write(state)
}

func (l *Line) Reviewed(
	cwd string,
	findings []wire.Finding,
) {
	if l == nil {
		return
	}
	l.append(cwd, findings)
	l.write(On)
}

func (l *Line) Failed() {
	if l == nil {
		return
	}
	l.write(NotReviewed)
}

func (l *Line) append(
	cwd string,
	findings []wire.Finding,
) {
	if len(findings) == 0 {
		return
	}
	seen := map[string]int{}
	var b strings.Builder
	for _, f := range findings {
		id := cwd + "\x00" + wire.ParseLocation(f.Location).Path + "\x00" + f.Rule
		seen[id]++
		sum := sha256.Sum256([]byte(id + "\x00" + strconv.Itoa(seen[id])))
		b.WriteString(hex.EncodeToString(sum[:8]) + "\n")
	}
	if err := os.MkdirAll(scratch.Dir(dirName), 0o700); err != nil {
		return
	}
	file, err := os.OpenFile(l.caughtPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.WriteString(b.String())
}

func (l *Line) caught() int {
	data, err := os.ReadFile(l.caughtPath())
	if err != nil {
		return 0
	}
	unique := map[string]bool{}
	for _, id := range strings.Fields(string(data)) {
		unique[id] = true
	}
	return len(unique)
}

func (l *Line) read() Snapshot {
	var s Snapshot
	data, err := os.ReadFile(l.sessionPath())
	if err != nil || json.Unmarshal(data, &s) != nil {
		return Snapshot{}
	}
	return s
}

func (l *Line) write(state string) {
	year, month, day := l.now().Date()
	data, err := json.Marshal(Snapshot{
		Version:   version,
		State:     state,
		Caught:    l.caught(),
		DayEndsMs: time.Date(year, month, day+1, 0, 0, 0, 0, l.now().Location()).UnixMilli(),
	})
	if err != nil {
		return
	}
	dir := scratch.Dir(dirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), l.sessionPath()) != nil {
		_ = os.Remove(tmp.Name())
	}
}

func (l *Line) cleanup() {
	entries, err := os.ReadDir(scratch.Dir(dirName))
	if err != nil {
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && l.now().Sub(info.ModTime()) > maxAge {
			_ = os.Remove(filepath.Join(scratch.Dir(dirName), e.Name()))
		}
	}
}

func (l *Line) sessionPath() string {
	return filepath.Join(scratch.Dir(dirName), l.server+"."+l.session+".json")
}

func (l *Line) caughtPath() string {
	return filepath.Join(scratch.Dir(dirName), l.server+"."+l.now().Format(time.DateOnly)+".caught")
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, s)
}
