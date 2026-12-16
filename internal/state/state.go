package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const (
	StateDirName   = ".clilk"
	StateFileName  = "state.json"
	CurrentVersion = 1
)

type State struct {
	Version        int                        `json:"version"`
	ActiveProfiles []string                   `json:"active_profiles"`
	ManagedLinks   map[string]ManagedLink     `json:"managed_links"`
	Contexts       map[string]AttachedContext `json:"contexts"`
}

type ManagedLink struct {
	Local     string    `json:"local"`
	RawTarget string    `json:"raw_target"`
	Target    string    `json:"target"`
	Profile   string    `json:"profile"`
	CreatedAt time.Time `json:"created_at"`
}

type AttachedContext struct {
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	AttachedAt time.Time         `json:"attached_at"`
	PID        int               `json:"pid,omitempty"`
	Socket     string            `json:"socket,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`
}

func NewEmpty() *State {
	return &State{
		Version:        CurrentVersion,
		ActiveProfiles: []string{},
		ManagedLinks:   map[string]ManagedLink{},
		Contexts:       map[string]AttachedContext{},
	}
}

func Path(projectRoot string) string {
	return filepath.Join(projectRoot, StateDirName, StateFileName)
}

func Load(projectRoot string) (*State, error) {
	path := Path(projectRoot)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewEmpty(), nil
		}
		return nil, fmt.Errorf("read state %s: %w", path, err)
	}

	st := NewEmpty()
	if err := json.Unmarshal(data, st); err != nil {
		return nil, fmt.Errorf("parse state %s: %w", path, err)
	}
	if st.Version == 0 {
		st.Version = CurrentVersion
	}
	if st.ActiveProfiles == nil {
		st.ActiveProfiles = []string{}
	}
	if st.ManagedLinks == nil {
		st.ManagedLinks = map[string]ManagedLink{}
	}
	if st.Contexts == nil {
		st.Contexts = map[string]AttachedContext{}
	}
	return st, nil
}

func Save(projectRoot string, st *State) error {
	if st.Version == 0 {
		st.Version = CurrentVersion
	}
	st.normalizeActiveProfiles()

	dir := filepath.Join(projectRoot, StateDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create state dir %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	data = append(data, '\n')

	target := Path(projectRoot)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename %s -> %s: %w", tmp, target, err)
	}
	return nil
}

func (s *State) AddActiveProfile(name string) {
	if !s.HasActiveProfile(name) {
		s.ActiveProfiles = append(s.ActiveProfiles, name)
	}
	s.normalizeActiveProfiles()
}

func (s *State) RemoveActiveProfile(name string) {
	out := make([]string, 0, len(s.ActiveProfiles))
	for _, p := range s.ActiveProfiles {
		if p != name {
			out = append(out, p)
		}
	}
	s.ActiveProfiles = out
}

func (s *State) HasActiveProfile(name string) bool {
	for _, p := range s.ActiveProfiles {
		if p == name {
			return true
		}
	}
	return false
}

func (s *State) LinksForProfile(name string) []ManagedLink {
	out := make([]ManagedLink, 0)
	for _, link := range s.ManagedLinks {
		if link.Profile == name {
			out = append(out, link)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Local < out[j].Local
	})
	return out
}

func (s *State) ManagedLocalPaths() []string {
	out := make([]string, 0, len(s.ManagedLinks))
	for local := range s.ManagedLinks {
		out = append(out, local)
	}
	sort.Strings(out)
	return out
}

func (s *State) normalizeActiveProfiles() {
	seen := make(map[string]struct{}, len(s.ActiveProfiles))
	out := make([]string, 0, len(s.ActiveProfiles))
	for _, p := range s.ActiveProfiles {
		if p == "" {
			continue
		}
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	sort.Strings(out)
	s.ActiveProfiles = out
}
