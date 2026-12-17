package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/gitexclude"
	"github.com/legenki/clilk/internal/state"
)

const (
	SeverityOK    = "ok"
	SeverityWarn  = "warn"
	SeverityError = "error"
)

type Issue struct {
	Check      string `json:"check"`
	Severity   string `json:"severity"`
	Path       string `json:"path,omitempty"`
	Message    string `json:"message"`
	Fixable    bool   `json:"fixable"`
	Fixed      bool   `json:"fixed,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

type Summary struct {
	OK    int `json:"ok"`
	Warn  int `json:"warn"`
	Error int `json:"error"`
	Fixed int `json:"fixed"`
}

type Report struct {
	ProjectRoot string  `json:"project_root"`
	Healthy     bool    `json:"healthy"`
	Issues      []Issue `json:"issues"`
	Summary     Summary `json:"summary"`
}

func Run(projectRoot string, fix bool) (*Report, error) {
	rep := &Report{
		ProjectRoot: projectRoot,
		Issues:      []Issue{},
	}

	// 1. Config & variable resolution
	cfg, err := config.Load(projectRoot)
	if errors.Is(err, config.ErrConfigNotFound) {
		// Not a problem: the project simply does not use link profiles. Reporting
		// it as an error sent agents (and a small model in the fm benchmark)
		// chasing a missing clilk.yaml instead of the real bug. Still check any
		// attached contexts (browser/devtap) so stale sockets are reported/fixed.
		rep.add(Issue{
			Check:    "config",
			Severity: SeverityOK,
			Path:     config.ConfigFileName,
			Message:  "no clilk.yaml: this project does not use link profiles",
		})
		if st, serr := state.Load(projectRoot); serr == nil {
			if cerr := checkAttachedContexts(projectRoot, st, fix, rep); cerr != nil {
				return nil, cerr
			}
		}
		rep.finalize()
		return rep, nil
	}
	if err != nil {
		rep.add(Issue{
			Check:      "config",
			Severity:   SeverityError,
			Path:       config.ConfigFileName,
			Message:    err.Error(),
			Suggestion: "Run 'clilk init' or fix syntax in clilk.yaml",
		})
		rep.finalize()
		return rep, nil
	}
	localCfg, err := config.LoadLocal(projectRoot)
	if err != nil {
		rep.add(Issue{
			Check:    "config",
			Severity: SeverityError,
			Path:     config.LocalConfigFileName,
			Message:  err.Error(),
		})
		rep.finalize()
		return rep, nil
	}
	globalVars, err := config.LoadGlobalVars()
	if err != nil {
		rep.add(Issue{
			Check:    "config",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("could not load global vars: %v", err),
		})
	}
	vars := config.CollectVars(cfg, localCfg, globalVars)

	// Validate all profile vars resolve
	profileNames := make([]string, 0, len(cfg.Profiles))
	for name := range cfg.Profiles {
		profileNames = append(profileNames, name)
	}
	sort.Strings(profileNames)

	resolvedByProfile := map[string]map[string]string{}
	varErrors := 0
	for _, pname := range profileNames {
		rawLinks, effErr := config.EffectiveProfileLinks(cfg, localCfg, pname)
		if effErr != nil {
			continue
		}
		resolvedByProfile[pname] = map[string]string{}
		linkKeys := make([]string, 0, len(rawLinks))
		for k := range rawLinks {
			linkKeys = append(linkKeys, k)
		}
		sort.Strings(linkKeys)
		for _, rawLocal := range linkKeys {
			normLocal, normErr := config.NormalizeLocalPath(rawLocal)
			if normErr != nil {
				varErrors++
				rep.add(Issue{
					Check:    "config",
					Severity: SeverityError,
					Path:     rawLocal,
					Message:  fmt.Sprintf("profile %q: %v", pname, normErr),
				})
				continue
			}
			target, _, expErr := config.ExpandTarget(projectRoot, rawLinks[rawLocal], vars)
			if expErr != nil {
				varErrors++
				rep.add(Issue{
					Check:      "config_vars",
					Severity:   SeverityError,
					Path:       normLocal,
					Message:    fmt.Sprintf("profile %q: %v", pname, expErr),
					Suggestion: "Define the missing variable in clilk.local.yaml, ~/.config/clilk/vars.yaml, or environment",
				})
				continue
			}
			resolvedByProfile[pname][normLocal] = target
		}
	}
	if varErrors == 0 {
		rep.add(Issue{
			Check:    "config",
			Severity: SeverityOK,
			Path:     config.ConfigFileName,
			Message:  "configuration and variables are valid",
		})
	}

	st, err := state.Load(projectRoot)
	if err != nil {
		rep.add(Issue{
			Check:    "state",
			Severity: SeverityError,
			Path:     state.Path(projectRoot),
			Message:  err.Error(),
		})
		rep.finalize()
		return rep, nil
	}

	stateDirty := false

	// 2. Managed links check
	managedLocals := st.ManagedLocalPaths()
	outsideTargets := map[string]string{} // local -> target

	for _, local := range managedLocals {
		entry := st.ManagedLinks[local]
		fullLocal := filepath.Join(projectRoot, filepath.FromSlash(local))

		if isOutsideRoot(projectRoot, entry.Target) {
			outsideTargets[local] = entry.Target
		}

		// Check if entry was removed from clilk.yaml
		cfgTarget, stillConfigured := resolvedByProfile[entry.Profile][local]
		info, lstatErr := os.Lstat(fullLocal)

		if !stillConfigured {
			iss := Issue{
				Check:      "stale_link",
				Severity:   SeverityWarn,
				Path:       local,
				Message:    fmt.Sprintf("managed link from profile %q is no longer in clilk.yaml", entry.Profile),
				Fixable:    true,
				Suggestion: "Run 'clilk doctor --fix' or 'clilk profile unlink' to remove stale link",
			}
			if fix {
				if os.IsNotExist(lstatErr) {
					delete(st.ManagedLinks, local)
					stateDirty = true
					iss.Fixed = true
					iss.Severity = SeverityOK
					iss.Message = "cleaned stale state entry (symlink already absent)"
				} else if lstatErr == nil && info.Mode()&os.ModeSymlink != 0 {
					if actual, rerr := readSymlinkResolved(fullLocal); rerr == nil && actual == entry.Target {
						if rmErr := os.Remove(fullLocal); rmErr == nil {
							delete(st.ManagedLinks, local)
							stateDirty = true
							iss.Fixed = true
							iss.Severity = SeverityOK
							iss.Message = "removed stale managed symlink"
						}
					}
				}
			}
			rep.add(iss)
			continue
		}

		switch {
		case os.IsNotExist(lstatErr):
			targetExists := pathExists(entry.Target)
			iss := Issue{
				Check:      "managed_links",
				Severity:   SeverityError,
				Path:       local,
				Message:    fmt.Sprintf("managed symlink is missing on disk (expected → %s)", entry.Target),
				Fixable:    targetExists,
				Suggestion: "Run 'clilk doctor --fix' or reapply the profile",
			}
			if fix && targetExists {
				if mkErr := os.MkdirAll(filepath.Dir(fullLocal), 0o755); mkErr == nil {
					if symErr := os.Symlink(entry.Target, fullLocal); symErr == nil {
						iss.Fixed = true
						iss.Severity = SeverityOK
						iss.Message = fmt.Sprintf("recreated missing symlink → %s", entry.Target)
					}
				}
			}
			rep.add(iss)

		case lstatErr != nil:
			rep.add(Issue{
				Check:    "managed_links",
				Severity: SeverityError,
				Path:     local,
				Message:  fmt.Sprintf("failed to inspect path: %v", lstatErr),
			})

		case info.Mode()&os.ModeSymlink == 0:
			rep.add(Issue{
				Check:      "link_conflict",
				Severity:   SeverityError,
				Path:       local,
				Message:    "managed symlink was replaced by a real file or directory",
				Fixable:    false,
				Suggestion: "Move or remove the real file/directory manually, then reapply the profile",
			})

		default:
			actual, rerr := readSymlinkResolved(fullLocal)
			if rerr != nil {
				rep.add(Issue{
					Check:    "managed_links",
					Severity: SeverityError,
					Path:     local,
					Message:  fmt.Sprintf("cannot read symlink: %v", rerr),
				})
				continue
			}

			// Config updated target while disk still has old managed target
			if actual == entry.Target && cfgTarget != entry.Target {
				iss := Issue{
					Check:      "target_drift",
					Severity:   SeverityWarn,
					Path:       local,
					Message:    fmt.Sprintf("clilk.yaml target changed (%s → %s)", entry.Target, cfgTarget),
					Fixable:    pathExists(cfgTarget),
					Suggestion: fmt.Sprintf("Run 'clilk doctor --fix' or 'clilk profile apply %s'", entry.Profile),
				}
				if fix && pathExists(cfgTarget) {
					if rmErr := os.Remove(fullLocal); rmErr == nil {
						if symErr := os.Symlink(cfgTarget, fullLocal); symErr == nil {
							entry.Target = cfgTarget
							entry.RawTarget = cfg.Profiles[entry.Profile][local]
							entry.CreatedAt = time.Now().UTC()
							st.ManagedLinks[local] = entry
							stateDirty = true
							iss.Fixed = true
							iss.Severity = SeverityOK
							iss.Message = fmt.Sprintf("updated symlink target to %s", cfgTarget)
							actual = cfgTarget
						}
					}
				}
				rep.add(iss)
			} else if actual != entry.Target {
				rep.add(Issue{
					Check:      "target_drift",
					Severity:   SeverityWarn,
					Path:       local,
					Message:    fmt.Sprintf("symlink points to %s instead of managed target %s", actual, entry.Target),
					Fixable:    false,
					Suggestion: fmt.Sprintf("Reapply with 'clilk profile apply %s --force' if intentional", entry.Profile),
				})
			}

			// Broken symlink check + target readability
			if _, statErr := os.Stat(fullLocal); statErr != nil {
				rep.add(Issue{
					Check:      "broken_symlink",
					Severity:   SeverityError,
					Path:       local,
					Message:    fmt.Sprintf("broken symlink: target %s does not exist or is inaccessible", actual),
					Fixable:    false,
					Suggestion: "Verify the target path exists or update clilk.yaml / clilk.local.yaml",
				})
			} else if f, openErr := os.Open(actual); openErr != nil {
				rep.add(Issue{
					Check:    "target_access",
					Severity: SeverityWarn,
					Path:     local,
					Message:  fmt.Sprintf("target %s is not readable: %v", actual, openErr),
				})
			} else {
				_ = f.Close()
			}
		}
	}

	// 3. Active profile links not yet applied
	for _, pname := range st.ActiveProfiles {
		resolved := resolvedByProfile[pname]
		if resolved == nil {
			continue
		}
		keys := make([]string, 0, len(resolved))
		for k := range resolved {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, local := range keys {
			if _, managed := st.ManagedLinks[local]; managed {
				continue
			}
			target := resolved[local]
			fullLocal := filepath.Join(projectRoot, filepath.FromSlash(local))
			_, lstatErr := os.Lstat(fullLocal)

			if lstatErr == nil {
				rep.add(Issue{
					Check:      "link_conflict",
					Severity:   SeverityError,
					Path:       local,
					Message:    fmt.Sprintf("active profile %q defines %s, but a file/directory already exists at that path", pname, local),
					Fixable:    false,
					Suggestion: fmt.Sprintf("Run 'clilk profile apply %s --force' to back up and link", pname),
				})
				continue
			}

			canFix := os.IsNotExist(lstatErr) && pathExists(target)
			iss := Issue{
				Check:      "active_profile_missing_links",
				Severity:   SeverityWarn,
				Path:       local,
				Message:    fmt.Sprintf("active profile %q has unapplied link → %s", pname, target),
				Fixable:    canFix,
				Suggestion: fmt.Sprintf("Run 'clilk doctor --fix' or 'clilk profile apply %s'", pname),
			}
			if fix && canFix {
				if mkErr := os.MkdirAll(filepath.Dir(fullLocal), 0o755); mkErr == nil {
					if symErr := os.Symlink(target, fullLocal); symErr == nil {
						st.ManagedLinks[local] = state.ManagedLink{
							Local:     local,
							RawTarget: cfg.Profiles[pname][local],
							Target:    target,
							Profile:   pname,
							CreatedAt: time.Now().UTC(),
						}
						stateDirty = true
						iss.Fixed = true
						iss.Severity = SeverityOK
						iss.Message = fmt.Sprintf("applied missing link from active profile %q → %s", pname, target)
						if isOutsideRoot(projectRoot, target) {
							outsideTargets[local] = target
						}
					}
				}
			}
			rep.add(iss)
		}
	}

	if stateDirty {
		if err := state.Save(projectRoot, st); err != nil {
			return nil, fmt.Errorf("save fixed state: %w", err)
		}
	}

	// 4. Git exclude sync check
	synced, inRepo, missingExcl, exclErr := gitexclude.IsSynced(projectRoot, st.ManagedLocalPaths())
	if exclErr != nil {
		rep.add(Issue{
			Check:    "git_exclude",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("failed to inspect .git/info/exclude: %v", exclErr),
		})
	} else if inRepo {
		if synced {
			rep.add(Issue{
				Check:    "git_exclude",
				Severity: SeverityOK,
				Path:     ".git/info/exclude",
				Message:  "managed links and metadata are excluded in .git/info/exclude",
			})
		} else {
			msg := ".git/info/exclude is out of sync with active CLILK links"
			if len(missingExcl) > 0 {
				msg = fmt.Sprintf(".git/info/exclude missing entries: %s", strings.Join(missingExcl, ", "))
			}
			iss := Issue{
				Check:      "git_exclude",
				Severity:   SeverityWarn,
				Path:       ".git/info/exclude",
				Message:    msg,
				Fixable:    true,
				Suggestion: "Run 'clilk doctor --fix' to sync .git/info/exclude",
			}
			if fix {
				if _, _, syncErr := gitexclude.Sync(projectRoot, st.ManagedLocalPaths()); syncErr == nil {
					iss.Fixed = true
					iss.Severity = SeverityOK
					iss.Message = "synced .git/info/exclude"
				}
			}
			rep.add(iss)
		}
	}

	// 5. Attached contexts health check
	if err := checkAttachedContexts(projectRoot, st, fix, rep); err != nil {
		return nil, err
	}

	// 6. Vite server.fs.allow & Docker symlink escape checks
	if len(outsideTargets) > 0 {
		checkViteFSAllow(projectRoot, outsideTargets, rep)
		checkDockerSymlinkEscape(projectRoot, outsideTargets, rep)
	}

	rep.finalize()
	return rep, nil
}

func checkViteFSAllow(projectRoot string, outsideTargets map[string]string, rep *Report) {
	viteConfigs := []string{
		"vite.config.ts",
		"vite.config.js",
		"vite.config.mts",
		"vite.config.mjs",
		"vite.config.cjs",
	}
	var foundPath string
	var content string
	for _, name := range viteConfigs {
		p := filepath.Join(projectRoot, name)
		if data, err := os.ReadFile(p); err == nil {
			foundPath = name
			content = string(data)
			break
		}
	}
	if foundPath == "" {
		return
	}

	hasAllow := strings.Contains(content, "fs.allow") ||
		(strings.Contains(content, "fs:") && strings.Contains(content, "allow:")) ||
		(strings.Contains(content, "strict:") && strings.Contains(content, "false"))
	if hasAllow {
		rep.add(Issue{
			Check:    "vite_fs_allow",
			Severity: SeverityOK,
			Path:     foundPath,
			Message:  "Vite config configures server.fs.allow / strict:false for external symlinks",
		})
		return
	}

	dirs := make([]string, 0, len(outsideTargets))
	for _, tgt := range outsideTargets {
		dirs = append(dirs, fmt.Sprintf("%q", tgt))
	}
	sort.Strings(dirs)
	rep.add(Issue{
		Check:    "vite_fs_allow",
		Severity: SeverityWarn,
		Path:     foundPath,
		Message:  fmt.Sprintf("%s detected with %d symlink(s) pointing outside project root, but server.fs.allow is not configured", foundPath, len(outsideTargets)),
		Fixable:  false,
		Suggestion: fmt.Sprintf(
			"Add server: { fs: { allow: ['.', %s] } } in %s so Vite can serve linked assets",
			strings.Join(dirs, ", "), foundPath,
		),
	})
}

func checkDockerSymlinkEscape(projectRoot string, outsideTargets map[string]string, rep *Report) {
	dockerFiles := []string{
		"Dockerfile",
		"docker-compose.yml",
		"docker-compose.yaml",
		"compose.yml",
		"compose.yaml",
	}
	var found []string
	for _, name := range dockerFiles {
		if pathExists(filepath.Join(projectRoot, name)) {
			found = append(found, name)
		}
	}
	if len(found) == 0 {
		return
	}

	locals := make([]string, 0, len(outsideTargets))
	for local := range outsideTargets {
		locals = append(locals, local)
	}
	sort.Strings(locals)
	rep.add(Issue{
		Check:      "docker_symlink_escape",
		Severity:   SeverityWarn,
		Path:       strings.Join(found, ", "),
		Message:    fmt.Sprintf("Docker config (%s) detected with symlink(s) pointing outside project root: %s", strings.Join(found, ", "), strings.Join(locals, ", ")),
		Fixable:    false,
		Suggestion: "Docker build context and container bind mounts cannot follow symlinks outside the mounted root; mount the target directories explicitly as volumes",
	})
}

func (r *Report) add(iss Issue) {
	r.Issues = append(r.Issues, iss)
}

func (r *Report) finalize() {
	r.Summary = Summary{}
	for _, iss := range r.Issues {
		if iss.Fixed {
			r.Summary.Fixed++
		}
		switch iss.Severity {
		case SeverityOK:
			r.Summary.OK++
		case SeverityWarn:
			r.Summary.Warn++
		case SeverityError:
			r.Summary.Error++
		}
	}
	r.Healthy = r.Summary.Error == 0
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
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

func isOutsideRoot(projectRoot, target string) bool {
	absRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		return true
	}
	if r, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = r
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return true
	}
	if r, err := filepath.EvalSymlinks(absTarget); err == nil {
		absTarget = r
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return true
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func checkAttachedContexts(projectRoot string, st *state.State, fix bool, rep *Report) error {
	if st == nil || len(st.Contexts) == 0 {
		return nil
	}
	ctxNames := make([]string, 0, len(st.Contexts))
	for k := range st.Contexts {
		ctxNames = append(ctxNames, k)
	}
	sort.Strings(ctxNames)
	ctxStateDirty := false
	for _, cname := range ctxNames {
		c := st.Contexts[cname]
		if c.Socket == "" {
			continue
		}
		client := browser.NewBridgeClient(c.Socket)
		hctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		h, herr := client.Health(hctx)
		cancel()
		if herr == nil && h.OK {
			rep.add(Issue{
				Check:    "contexts",
				Severity: SeverityOK,
				Path:     cname,
				Message:  fmt.Sprintf("context %q (%s) is alive (pid %d)", cname, c.Type, h.PID),
			})
			continue
		}
		iss := Issue{
			Check:      "contexts",
			Severity:   SeverityWarn,
			Path:       cname,
			Message:    fmt.Sprintf("attached context %q bridge is not responding (stale socket %s)", cname, c.Socket),
			Fixable:    true,
			Suggestion: fmt.Sprintf("Run 'clilk doctor --fix' or 'clilk ctx detach %s' to clean up stale state", cname),
		}
		if fix {
			_ = os.Remove(c.Socket)
			delete(st.Contexts, cname)
			ctxStateDirty = true
			iss.Fixed = true
			iss.Severity = SeverityOK
			iss.Message = fmt.Sprintf("cleaned stale context %q", cname)
		}
		rep.add(iss)
	}
	if ctxStateDirty {
		if err := state.Save(projectRoot, st); err != nil {
			return fmt.Errorf("save cleaned contexts state: %w", err)
		}
	}
	return nil
}
