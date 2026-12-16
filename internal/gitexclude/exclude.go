package gitexclude

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	StartMarker = "# >>> clilk managed (do not edit)"
	EndMarker   = "# <<< clilk managed"
)

func FindRepo(projectRoot string) (repoRoot string, excludePath string, ok bool, err error) {
	absRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		return "", "", false, fmt.Errorf("abs path %s: %w", projectRoot, err)
	}
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = resolved
	}

	cur := absRoot
	for {
		dotGit := filepath.Join(cur, ".git")
		info, statErr := os.Lstat(dotGit)
		if statErr == nil {
			if info.IsDir() {
				return cur, filepath.Join(dotGit, "info", "exclude"), true, nil
			}
			// .git file (worktree or submodule)
			gitDir, parseErr := parseGitDirFile(dotGit, cur)
			if parseErr != nil {
				return "", "", false, parseErr
			}
			commonDir := resolveCommonDir(gitDir)
			return cur, filepath.Join(commonDir, "info", "exclude"), true, nil
		}
		if !os.IsNotExist(statErr) {
			return "", "", false, fmt.Errorf("stat %s: %w", dotGit, statErr)
		}

		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", false, nil
		}
		cur = parent
	}
}

func ExpectedEntries(projectRoot, repoRoot string, managedLocals []string) []string {
	absProj, _ := filepath.Abs(projectRoot)
	if resolved, err := filepath.EvalSymlinks(absProj); err == nil {
		absProj = resolved
	}
	absRepo, _ := filepath.Abs(repoRoot)
	if resolved, err := filepath.EvalSymlinks(absRepo); err == nil {
		absRepo = resolved
	}

	relPrefix := ""
	if rel, err := filepath.Rel(absRepo, absProj); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		relPrefix = filepath.ToSlash(rel)
	}

	raw := make([]string, 0, len(managedLocals)+2)
	raw = append(raw, ".clilk/", "clilk.local.yaml")
	raw = append(raw, managedLocals...)

	seen := make(map[string]struct{}, len(raw))
	entries := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(item)), "./")
		item = strings.TrimPrefix(item, "/")
		if item == "" {
			continue
		}
		var entry string
		if relPrefix != "" {
			entry = "/" + relPrefix + "/" + item
		} else {
			entry = "/" + item
		}
		if _, exists := seen[entry]; !exists {
			seen[entry] = struct{}{}
			entries = append(entries, entry)
		}
	}
	sort.Strings(entries)
	return entries
}

func Sync(projectRoot string, managedLocals []string) (updated bool, inGitRepo bool, err error) {
	repoRoot, excludePath, ok, err := FindRepo(projectRoot)
	if err != nil || !ok {
		return false, ok, err
	}

	entries := ExpectedEntries(projectRoot, repoRoot, managedLocals)
	var existing string
	if data, readErr := os.ReadFile(excludePath); readErr == nil {
		existing = string(data)
	} else if !os.IsNotExist(readErr) {
		return false, true, fmt.Errorf("read %s: %w", excludePath, readErr)
	}

	next := renderExcludeContent(existing, entries)
	if next == existing {
		return false, true, nil
	}

	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		return false, true, fmt.Errorf("create dir for %s: %w", excludePath, err)
	}
	if err := os.WriteFile(excludePath, []byte(next), 0o644); err != nil {
		return false, true, fmt.Errorf("write %s: %w", excludePath, err)
	}
	return true, true, nil
}

func IsSynced(projectRoot string, managedLocals []string) (synced bool, inGitRepo bool, missing []string, err error) {
	repoRoot, excludePath, ok, err := FindRepo(projectRoot)
	if err != nil || !ok {
		return true, ok, nil, err
	}

	entries := ExpectedEntries(projectRoot, repoRoot, managedLocals)
	data, readErr := os.ReadFile(excludePath)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return false, true, entries, nil
		}
		return false, true, nil, fmt.Errorf("read %s: %w", excludePath, readErr)
	}

	existing := string(data)
	blockEntries := extractManagedBlock(existing)
	present := make(map[string]struct{}, len(blockEntries))
	for _, e := range blockEntries {
		present[e] = struct{}{}
	}

	for _, want := range entries {
		if _, found := present[want]; !found {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		return false, true, missing, nil
	}
	// Also check for extra stale entries inside the managed block.
	if len(blockEntries) != len(entries) {
		return false, true, nil, nil
	}
	return true, true, nil, nil
}

func renderExcludeContent(existing string, entries []string) string {
	var blockLines []string
	blockLines = append(blockLines, StartMarker)
	blockLines = append(blockLines, entries...)
	blockLines = append(blockLines, EndMarker)
	block := strings.Join(blockLines, "\n")

	lines := strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n")
	startIdx, endIdx := -1, -1
	for i, line := range lines {
		if strings.TrimSpace(line) == StartMarker && startIdx == -1 {
			startIdx = i
		} else if strings.TrimSpace(line) == EndMarker && startIdx != -1 {
			endIdx = i
			break
		}
	}

	if startIdx != -1 && endIdx != -1 {
		before := lines[:startIdx]
		after := lines[endIdx+1:]
		var out []string
		out = append(out, before...)
		out = append(out, blockLines...)
		out = append(out, after...)
		joined := strings.Join(out, "\n")
		if !strings.HasSuffix(joined, "\n") {
			joined += "\n"
		}
		return joined
	}

	trimmed := strings.TrimRight(existing, "\n")
	if trimmed == "" {
		return block + "\n"
	}
	return trimmed + "\n\n" + block + "\n"
}

func extractManagedBlock(content string) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	inBlock := false
	var out []string
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == StartMarker {
			inBlock = true
			continue
		}
		if t == EndMarker && inBlock {
			break
		}
		if inBlock && t != "" {
			out = append(out, t)
		}
	}
	return out
}

func parseGitDirFile(dotGitPath, repoRoot string) (string, error) {
	data, err := os.ReadFile(dotGitPath)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", dotGitPath, err)
	}
	line := strings.TrimSpace(string(data))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return "", fmt.Errorf("invalid .git file %s", dotGitPath)
	}
	rawDir := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if !filepath.IsAbs(rawDir) {
		rawDir = filepath.Join(repoRoot, rawDir)
	}
	return filepath.Clean(rawDir), nil
}

func resolveCommonDir(gitDir string) string {
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}
	raw := strings.TrimSpace(string(data))
	if raw == "" {
		return gitDir
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(gitDir, raw)
	}
	return filepath.Clean(raw)
}
