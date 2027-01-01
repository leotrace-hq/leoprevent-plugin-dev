package reviewlog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/leotrace-hq/leoprevent-plugin/client/internal/scratch"
)

const (
	keepFor     = 30 * 24 * time.Hour
	verdictsDir = "verdicts"
)

var errNoKey = errors.New("reviewlog: no repository or review id")

type File struct {
	Path     string   `json:"path"`
	Checked  []string `json:"checked,omitempty"`
	Harmless []string `json:"harmless,omitempty"`
}

type Finding struct {
	Rule        string `json:"rule"`
	Name        string `json:"name,omitempty"`
	Path        string `json:"path"`
	Label       string `json:"label,omitempty"`
	Unplaced    bool   `json:"unplaced,omitempty"`
	Preexisting bool   `json:"preexisting,omitempty"`
}

func (f Finding) Location() string {
	if f.Label == "" {
		return f.Path
	}
	return f.Label + "/" + f.Path
}

type Review struct {
	ID       string    `json:"id"`
	RewakeOf string    `json:"rewake_of,omitempty"`
	At       time.Time `json:"at"`
	Files    []File    `json:"files,omitempty"`
	Findings []Finding `json:"findings,omitempty"`
}

type StillOpen struct {
	Rule     string `json:"rule"`
	Location string `json:"location"`
}

type Verdict struct {
	Open        []StillOpen `json:"open"`
	CodeChanged bool        `json:"code_changed"`
}

func HashLines(
	text string,
) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if h := HashLine(line); h != "" {
			out = append(out, h)
		}
	}
	return out
}

func HashLine(
	line string,
) string {
	line = strings.TrimRight(line, " \t\r")
	if strings.TrimSpace(line) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(line))
	return hex.EncodeToString(sum[:8])
}

func Save(
	repo string,
	r Review,
) error {
	if repo == "" || r.ID == "" {
		return errNoKey
	}
	sweep()
	return write(repoDir(repo), r.ID, r)
}

func SaveVerdict(
	reviewID string,
	v Verdict,
) error {
	if reviewID == "" {
		return errNoKey
	}
	return write(verdictDir(), reviewID, v)
}

func Load(
	repo string,
) []Review {
	if repo == "" {
		return nil
	}
	dir := repoDir(repo)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Review
	for _, e := range entries {
		var r Review
		if read(filepath.Join(dir, e.Name()), &r) && r.ID != "" {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

func LoadVerdict(
	reviewID string,
) (Verdict, bool) {
	var v Verdict
	ok := reviewID != "" && read(filepath.Join(verdictDir(), fileName(reviewID)), &v)
	return v, ok
}

func repoDir(
	repo string,
) string {
	return filepath.Join(scratch.Dir("reviewed"), key(repo))
}

func verdictDir() string {
	return filepath.Join(scratch.Dir("reviewed"), verdictsDir)
}

func key(
	s string,
) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

func fileName(
	id string,
) string {
	return key(id) + ".json"
}

func read(
	path string,
	into any,
) bool {
	if !strings.HasSuffix(path, ".json") {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, into) == nil
}

func write(
	dir string,
	id string,
	value any,
) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, fileName(id))); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

func sweep() {
	base := scratch.Dir("reviewed")
	dirs, err := os.ReadDir(base)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-keepFor)
	for _, d := range dirs {
		dir := filepath.Join(base, d.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
		_ = os.Remove(dir)
	}
}
