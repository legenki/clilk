package proc

import (
	"regexp"
	"strings"
	"time"
)

// LogProblem is one error from the dev server's output with its noise removed.
//
// A Python traceback or a Node stack trace arrives as 10-40 log lines, most of
// them frames inside the standard library or node_modules. For an agent (and
// especially a small model with a short context) the useful part is the
// exception line and the frames in the project, so a problem keeps exactly
// that and says how many library frames it dropped. Repeated identical
// problems collapse with Count.
type LogProblem struct {
	Kind          string    `json:"kind"` // traceback, stack, line
	Text          string    `json:"text"` // exception or error line
	Frames        []string  `json:"frames,omitempty"`
	OmittedFrames int       `json:"omitted_frames,omitempty"`
	Context       string    `json:"context,omitempty"` // error line printed right before a traceback
	Count         int       `json:"count"`
	FirstSeen     time.Time `json:"first_seen"`
	LastSeen      time.Time `json:"last_seen"`
	IDs           []uint64  `json:"-"` // line IDs; kept out of JSON to save agent tokens
}

var (
	pyFrame   = regexp.MustCompile(`^\s*File "([^"]+)", line (\d+), in (.+)$`)
	nodeFrame = regexp.MustCompile(`^\s+at (?:(.+?) \()?(.+?):(\d+)(?::\d+)?\)?$`)
	digits    = regexp.MustCompile(`\b\d{4,}\b`)
)

func libraryPath(p string) bool {
	if strings.HasPrefix(p, "internal/") {
		return true
	}
	for _, s := range []string{"/lib/python", "site-packages", "dist-packages", "<frozen", "Python.framework",
		"node_modules", "node:internal", "<anonymous>"} {
		if strings.Contains(p, s) {
			return true
		}
	}
	return false
}

func isDecoration(t string) bool {
	s := strings.TrimSpace(t)
	return s == "" || strings.Trim(s, "-=~^ ") == ""
}

// ExtractProblems turns raw log lines into problems. It reads all lines (not
// only error-level ones), because traceback frames are not error-level.
// Frame paths under one of roots are shown relative to it.
func ExtractProblems(entries []LogEntry, roots ...string) []LogProblem {
	rel := func(p string) string {
		for _, r := range roots {
			for _, pre := range []string{r, "/private" + r} {
				if pre != "" && pre != "/private" && strings.HasPrefix(p, pre+"/") {
					return strings.TrimPrefix(p, pre+"/")
				}
			}
		}
		return p
	}
	out := []LogProblem{}
	index := map[string]int{}
	add := func(p LogProblem, ids []uint64, first, last time.Time) {
		key := p.Kind + "|" + digits.ReplaceAllString(p.Text, "#") + "|" + strings.Join(p.Frames, "|")
		if i, ok := index[key]; ok {
			out[i].Count++
			out[i].IDs = append(out[i].IDs, ids...)
			out[i].LastSeen = last
			return
		}
		p.Count, p.IDs, p.FirstSeen, p.LastSeen = 1, ids, first, last
		index[key] = len(out)
		out = append(out, p)
	}

	for i := 0; i < len(entries); i++ {
		e := entries[i]
		text := strings.TrimRight(e.Text, " \r")

		// Python: "Traceback (most recent call last):" ... indented frames ... "KeyError: 'X'"
		if strings.TrimSpace(text) == "Traceback (most recent call last):" {
			p := LogProblem{Kind: "traceback"}
			ids := []uint64{e.ID}
			if i > 0 && entries[i-1].Level == "error" && !isDecoration(entries[i-1].Text) &&
				!strings.HasPrefix(strings.TrimSpace(entries[i-1].Text), "File ") {
				p.Context = strings.TrimSpace(entries[i-1].Text)
			}
			j := i + 1
			for ; j < len(entries); j++ {
				t := entries[j].Text
				ids = append(ids, entries[j].ID)
				if m := pyFrame.FindStringSubmatch(t); m != nil {
					if libraryPath(m[1]) {
						p.OmittedFrames++
					} else {
						frame := rel(m[1]) + ":" + m[2] + " in " + m[3]
						// keep the source line under a project frame: it often names
						// the cause (in the fm benchmark, os.environ["APP_CONFIG"])
						if j+1 < len(entries) {
							code := entries[j+1].Text
							if (strings.HasPrefix(code, " ") || strings.HasPrefix(code, "\t")) &&
								!pyFrame.MatchString(code) && !isDecoration(code) {
								frame += ": " + strings.TrimSpace(code)
							}
						}
						p.Frames = append(p.Frames, frame)
					}
					continue
				}
				if strings.HasPrefix(t, " ") || strings.HasPrefix(t, "\t") || isDecoration(t) ||
					strings.HasPrefix(t, "During handling") || strings.HasPrefix(t, "The above exception") {
					continue
				}
				p.Text = strings.TrimSpace(t) // the exception line ends the traceback
				break
			}
			if p.Text == "" {
				p.Text = "Traceback (incomplete)"
			}
			end := j
			if end >= len(entries) {
				end = len(entries) - 1
			}
			add(p, ids, e.Timestamp, entries[end].Timestamp)
			i = end
			continue
		}

		// Node/JS: an error line followed by "    at fn (file:line:col)" frames
		if e.Level == "error" && i+1 < len(entries) && nodeFrame.MatchString(entries[i+1].Text) {
			p := LogProblem{Kind: "stack", Text: strings.TrimSpace(text)}
			ids := []uint64{e.ID}
			j := i + 1
			for ; j < len(entries); j++ {
				m := nodeFrame.FindStringSubmatch(entries[j].Text)
				if m == nil {
					break
				}
				ids = append(ids, entries[j].ID)
				if libraryPath(m[2]) {
					p.OmittedFrames++
				} else {
					fn := m[1]
					if fn == "" {
						fn = "<anonymous>"
					}
					p.Frames = append(p.Frames, rel(m[2])+":"+m[3]+" in "+fn)
				}
			}
			add(p, ids, e.Timestamp, entries[j-1].Timestamp)
			i = j - 1
			continue
		}

		if e.Level == "error" && !isDecoration(text) {
			// a line that only introduces the traceback that follows is kept as its context
			if i+1 < len(entries) && strings.TrimSpace(entries[i+1].Text) == "Traceback (most recent call last):" {
				continue
			}
			add(LogProblem{Kind: "line", Text: strings.TrimSpace(text)}, []uint64{e.ID}, e.Timestamp, e.Timestamp)
		}
	}
	return out
}
