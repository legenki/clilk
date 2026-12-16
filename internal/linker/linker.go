package linker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/gitexclude"
	"github.com/legenki/clilk/internal/state"
)

type ApplyOptions struct {
	DryRun       bool
	Force        bool
	AllowMissing bool
}

type ApplyAction struct {
	Local      string `json:"local"`
	RawTarget  string `json:"raw_target"`
	Target     string `json:"target"`
	Status     string `json:"status"`
	BackupPath string `json:"backup_path,omitempty"`
	Warning    string `json:"warning,omitempty"`
	Error      string `json:"error,omitempty"`
}

type ApplyResult struct {
	Profile           string        `json:"profile"`
	DryRun            bool          `json:"dry_run"`
	Actions           []ApplyAction `json:"actions"`
	GitExcludeUpdated bool          `json:"git_exclude_updated"`
}

type UnlinkOptions struct {
	DryRun bool
	All    bool
}

type UnlinkAction struct {
	Local   string `json:"local"`
	Target  string `json:"target"`
	Profile string `json:"profile"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type UnlinkResult struct {
	Profile           string         `json:"profile,omitempty"`
	All               bool           `json:"all,omitempty"`
	DryRun            bool           `json:"dry_run"`
	Actions           []UnlinkAction `json:"actions"`
	GitExcludeUpdated bool           `json:"git_exclude_updated"`
}

type ProfileSummary struct {
	Name      string `json:"name"`
	LinkCount int    `json:"link_count"`
	Active    bool   `json:"active"`
}

type LinkStatus struct {
	Local          string `json:"local"`
	Profile        string `json:"profile"`
	RawTarget      string `json:"raw_target"`
	ExpectedTarget string `json:"expected_target"`
	ActualTarget   string `json:"actual_target,omitempty"`
	State          string `json:"state"` // ok, broken, missing, drift, not_symlink
}

type StatusReport struct {
	ProjectRoot    string                           `json:"project_root"`
	ConfigPath     string                           `json:"config_path"`
	ActiveProfiles []string                         `json:"active_profiles"`
	Profiles       []ProfileSummary                 `json:"profiles"`
	Links          []LinkStatus                     `json:"links"`
	Contexts       map[string]state.AttachedContext `json:"contexts"`
}

type plannedLink struct {
	local      string
	fullLocal  string
	rawTarget  string
	target     string
	action     string // create, update, unchanged, backup_and_create
	warning    string
	backupPath string
}

func Apply(projectRoot, profile string, opts ApplyOptions) (*ApplyResult, error) {
	cfg, err := config.Load(projectRoot)
	if err != nil {
		return nil, err
	}
	localCfg, err := config.LoadLocal(projectRoot)
	if err != nil {
		return nil, err
	}
	globalVars, err := config.LoadGlobalVars()
	if err != nil {
		return nil, err
	}
	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}

	rawLinks, err := config.EffectiveProfileLinks(cfg, localCfg, profile)
	if err != nil {
		return nil, err
	}

	vars := config.CollectVars(cfg, localCfg, globalVars)

	keys := make([]string, 0, len(rawLinks))
	for k := range rawLinks {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// Phase 1: validate and plan every link before mutating disk.
	planned := make([]plannedLink, 0, len(keys))
	result := &ApplyResult{
		Profile: profile,
		DryRun:  opts.DryRun,
		Actions: make([]ApplyAction, 0, len(keys)),
	}

	for _, rawLocal := range keys {
		normLocal, err := config.NormalizeLocalPath(rawLocal)
		if err != nil {
			return nil, err
		}
		rawTarget := rawLinks[rawLocal]
		resolvedTarget, _, err := config.ExpandTarget(projectRoot, rawTarget, vars)
		if err != nil {
			return nil, err
		}

		if !opts.AllowMissing {
			if _, statErr := os.Stat(resolvedTarget); statErr != nil {
				if os.IsNotExist(statErr) {
					return nil, fmt.Errorf("target does not exist for %q: %s (pass --allow-missing to link anyway)", normLocal, resolvedTarget)
				}
				return nil, fmt.Errorf("stat target %s: %w", resolvedTarget, statErr)
			}
		}

		fullLocal := filepath.Join(projectRoot, filepath.FromSlash(normLocal))
		p := plannedLink{
			local:     normLocal,
			fullLocal: fullLocal,
			rawTarget: rawTarget,
			target:    resolvedTarget,
		}

		info, lstatErr := os.Lstat(fullLocal)
		switch {
		case os.IsNotExist(lstatErr):
			p.action = "create"
		case lstatErr != nil:
			return nil, fmt.Errorf("lstat %s: %w", fullLocal, lstatErr)
		case info.Mode()&os.ModeSymlink != 0:
			existingTarget, readErr := readSymlinkResolved(fullLocal)
			if readErr != nil {
				return nil, fmt.Errorf("readlink %s: %w", fullLocal, readErr)
			}
			managed, isManaged := st.ManagedLinks[normLocal]
			if existingTarget == resolvedTarget {
				if isManaged && managed.Profile != profile && !opts.Force {
					return nil, fmt.Errorf("conflict at %q: already managed by profile %q (pass --force to take over)", normLocal, managed.Profile)
				}
				p.action = "unchanged"
			} else if isManaged && managed.Profile == profile {
				p.action = "update"
			} else if isManaged && managed.Profile != profile {
				if !opts.Force {
					return nil, fmt.Errorf("conflict at %q: already linked by profile %q -> %s (unlink it or pass --force)", normLocal, managed.Profile, managed.Target)
				}
				p.action = "update"
				p.warning = fmt.Sprintf("reassigned link from profile %q (%s)", managed.Profile, managed.Target)
			} else {
				if !opts.Force {
					return nil, fmt.Errorf("conflict at %q: unmanaged symlink exists -> %s (pass --force to replace)", normLocal, existingTarget)
				}
				p.action = "update"
				p.warning = fmt.Sprintf("replaced unmanaged symlink (-> %s)", existingTarget)
			}
		default:
			// Real file or directory exists
			if !opts.Force {
				return nil, fmt.Errorf("conflict at %q: real file or directory exists (refusing to overwrite; pass --force to back up and replace)", normLocal)
			}
			p.action = "backup_and_create"
			p.backupPath = uniqueBackupPath(fullLocal)
			p.warning = fmt.Sprintf("existing real path backed up to %s", p.backupPath)
		}

		planned = append(planned, p)
	}

	// Phase 2: dry-run reporting or apply mutations.
	now := time.Now().UTC()
	for _, p := range planned {
		act := ApplyAction{
			Local:      p.local,
			RawTarget:  p.rawTarget,
			Target:     p.target,
			BackupPath: p.backupPath,
			Warning:    p.warning,
		}

		if opts.DryRun {
			switch p.action {
			case "create":
				act.Status = "would_create"
			case "update":
				act.Status = "would_update"
			case "unchanged":
				act.Status = "unchanged"
			case "backup_and_create":
				act.Status = "would_backup_and_create"
			}
			result.Actions = append(result.Actions, act)
			continue
		}

		switch p.action {
		case "create":
			if err := os.MkdirAll(filepath.Dir(p.fullLocal), 0o755); err != nil {
				return nil, fmt.Errorf("create parent dir for %s: %w", p.local, err)
			}
			if err := os.Symlink(p.target, p.fullLocal); err != nil {
				return nil, fmt.Errorf("create symlink %s -> %s: %w", p.local, p.target, err)
			}
			act.Status = "created"
		case "update":
			if err := os.Remove(p.fullLocal); err != nil {
				return nil, fmt.Errorf("remove old symlink %s: %w", p.local, err)
			}
			if err := os.Symlink(p.target, p.fullLocal); err != nil {
				return nil, fmt.Errorf("recreate symlink %s -> %s: %w", p.local, p.target, err)
			}
			act.Status = "updated"
		case "unchanged":
			act.Status = "unchanged"
		case "backup_and_create":
			if err := os.Rename(p.fullLocal, p.backupPath); err != nil {
				return nil, fmt.Errorf("backup %s -> %s: %w", p.local, p.backupPath, err)
			}
			if err := os.Symlink(p.target, p.fullLocal); err != nil {
				return nil, fmt.Errorf("create symlink %s -> %s: %w", p.local, p.target, err)
			}
			act.Status = "backed_up_and_created"
		}

		st.ManagedLinks[p.local] = state.ManagedLink{
			Local:     p.local,
			RawTarget: p.rawTarget,
			Target:    p.target,
			Profile:   profile,
			CreatedAt: now,
		}
		result.Actions = append(result.Actions, act)
	}

	if !opts.DryRun {
		st.AddActiveProfile(profile)
		if err := state.Save(projectRoot, st); err != nil {
			return nil, err
		}
		updated, _, err := gitexclude.Sync(projectRoot, st.ManagedLocalPaths())
		if err != nil {
			return nil, fmt.Errorf("sync .git/info/exclude: %w", err)
		}
		result.GitExcludeUpdated = updated
	}

	return result, nil
}

func Unlink(projectRoot, profile string, opts UnlinkOptions) (*UnlinkResult, error) {
	if !opts.All && profile == "" {
		return nil, fmt.Errorf("specify a profile name or pass --all")
	}

	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}

	var targets []state.ManagedLink
	if opts.All {
		for _, link := range st.ManagedLinks {
			targets = append(targets, link)
		}
		sort.Slice(targets, func(i, j int) bool {
			return targets[i].Local < targets[j].Local
		})
	} else {
		targets = st.LinksForProfile(profile)
	}

	result := &UnlinkResult{
		Profile: profile,
		All:     opts.All,
		DryRun:  opts.DryRun,
		Actions: make([]UnlinkAction, 0, len(targets)),
	}

	profilesTouched := map[string]struct{}{}
	if profile != "" {
		profilesTouched[profile] = struct{}{}
	}
	profilesWithSkipped := map[string]bool{}

	for _, entry := range targets {
		profilesTouched[entry.Profile] = struct{}{}
		fullLocal := filepath.Join(projectRoot, filepath.FromSlash(entry.Local))
		act := UnlinkAction{
			Local:   entry.Local,
			Target:  entry.Target,
			Profile: entry.Profile,
		}

		info, lstatErr := os.Lstat(fullLocal)
		switch {
		case os.IsNotExist(lstatErr):
			act.Status = "already_missing"
			act.Message = "symlink already absent; cleaned state"
			if !opts.DryRun {
				delete(st.ManagedLinks, entry.Local)
			}
		case lstatErr != nil:
			return nil, fmt.Errorf("lstat %s: %w", fullLocal, lstatErr)
		case info.Mode()&os.ModeSymlink == 0:
			act.Status = "skipped_not_symlink"
			act.Message = "refused to remove: path is now a real file or directory"
			profilesWithSkipped[entry.Profile] = true
		default:
			actualTarget, readErr := readSymlinkResolved(fullLocal)
			if readErr != nil {
				return nil, fmt.Errorf("readlink %s: %w", fullLocal, readErr)
			}
			if actualTarget != entry.Target {
				act.Status = "skipped_target_mismatch"
				act.Message = fmt.Sprintf("refused to remove: symlink points to %s instead of recorded %s", actualTarget, entry.Target)
				profilesWithSkipped[entry.Profile] = true
			} else if opts.DryRun {
				act.Status = "would_remove"
			} else {
				if err := os.Remove(fullLocal); err != nil {
					return nil, fmt.Errorf("remove symlink %s: %w", entry.Local, err)
				}
				delete(st.ManagedLinks, entry.Local)
				act.Status = "removed"
			}
		}

		result.Actions = append(result.Actions, act)
	}

	if !opts.DryRun {
		if opts.All {
			for _, p := range append([]string(nil), st.ActiveProfiles...) {
				if !profilesWithSkipped[p] {
					st.RemoveActiveProfile(p)
				}
			}
		} else {
			for p := range profilesTouched {
				if !profilesWithSkipped[p] {
					st.RemoveActiveProfile(p)
				}
			}
		}
		if err := state.Save(projectRoot, st); err != nil {
			return nil, err
		}
		updated, _, err := gitexclude.Sync(projectRoot, st.ManagedLocalPaths())
		if err != nil {
			return nil, fmt.Errorf("sync .git/info/exclude: %w", err)
		}
		result.GitExcludeUpdated = updated
	}

	return result, nil
}

func Status(projectRoot string) (*StatusReport, error) {
	cfg, err := config.Load(projectRoot)
	if err != nil {
		return nil, err
	}
	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}

	profileNames := make([]string, 0, len(cfg.Profiles))
	for name := range cfg.Profiles {
		profileNames = append(profileNames, name)
	}
	sort.Strings(profileNames)

	profiles := make([]ProfileSummary, 0, len(profileNames))
	for _, name := range profileNames {
		profiles = append(profiles, ProfileSummary{
			Name:      name,
			LinkCount: len(cfg.Profiles[name]),
			Active:    st.HasActiveProfile(name),
		})
	}

	locals := st.ManagedLocalPaths()
	links := make([]LinkStatus, 0, len(locals))
	for _, local := range locals {
		entry := st.ManagedLinks[local]
		links = append(links, inspectManagedLink(projectRoot, entry))
	}

	return &StatusReport{
		ProjectRoot:    projectRoot,
		ConfigPath:     filepath.Join(projectRoot, config.ConfigFileName),
		ActiveProfiles: st.ActiveProfiles,
		Profiles:       profiles,
		Links:          links,
		Contexts:       st.Contexts,
	}, nil
}

func inspectManagedLink(projectRoot string, entry state.ManagedLink) LinkStatus {
	ls := LinkStatus{
		Local:          entry.Local,
		Profile:        entry.Profile,
		RawTarget:      entry.RawTarget,
		ExpectedTarget: entry.Target,
	}
	fullLocal := filepath.Join(projectRoot, filepath.FromSlash(entry.Local))
	info, err := os.Lstat(fullLocal)
	if err != nil {
		if os.IsNotExist(err) {
			ls.State = "missing"
			return ls
		}
		ls.State = "broken"
		return ls
	}
	if info.Mode()&os.ModeSymlink == 0 {
		ls.State = "not_symlink"
		return ls
	}
	actual, err := readSymlinkResolved(fullLocal)
	if err != nil {
		ls.State = "broken"
		return ls
	}
	ls.ActualTarget = actual
	if actual != entry.Target {
		ls.State = "drift"
		return ls
	}
	if _, err := os.Stat(fullLocal); err != nil {
		ls.State = "broken"
		return ls
	}
	ls.State = "ok"
	return ls
}

func readSymlinkResolved(linkPath string) (string, error) {
	target, err := os.Readlink(linkPath)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(linkPath), target)
	}
	return filepath.Clean(target), nil
}

func uniqueBackupPath(fullLocal string) string {
	stamp := time.Now().Format("20060102-150405")
	base := fmt.Sprintf("%s.clilk-backup-%s", fullLocal, stamp)
	if _, err := os.Lstat(base); os.IsNotExist(err) {
		return base
	}
	for i := 1; i < 1000; i++ {
		candidate := fmt.Sprintf("%s-%d", base, i)
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return fmt.Sprintf("%s-%d", base, time.Now().UnixNano())
}
