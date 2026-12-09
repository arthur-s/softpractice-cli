package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/arthur-s/softpractice-cli/internal/learnercli"
)

const (
	projectRegistrySchemaVersion = 1
	maxRegisteredProjects        = 50
	projectRegistryLockTimeout   = 5 * time.Second
)

var errRegistryCorrupt = errors.New("project registry is corrupted")

type projectRegistry struct {
	SchemaVersion int                 `json:"schema_version"`
	Projects      []registeredProject `json:"projects"`
}

type registeredProject struct {
	Path      string    `json:"path"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// projectRegistryStore persists paths of linked lesson projects created,
// restored, or used by this CLI, next to config.json. It lives outside every
// learner repository so global MCP clients (such as Claude Desktop) can
// discover projects after a reboot without adding files to starter archives.
type projectRegistryStore struct{ Path string }

func projectRegistryStoreFromConfig(store configStore) (projectRegistryStore, bool) {
	if strings.TrimSpace(store.Path) == "" {
		return projectRegistryStore{}, false
	}
	return projectRegistryStore{Path: filepath.Join(filepath.Dir(store.Path), "projects.json")}, true
}

func recordKnownProject(ctx context.Context, directory string) {
	store, ok := projectRegistryStoreFromConfig(settingsFromContext(ctx).Config)
	if !ok {
		return
	}
	lockCtx, cancel := context.WithTimeout(ctx, projectRegistryLockTimeout)
	defer cancel()
	_ = store.Record(lockCtx, directory)
}

// Keep the lock file in place: deleting it could let another process lock a
// different inode while a previous holder is still updating the registry.
func (s projectRegistryStore) lock(ctx context.Context) (func(), error) {
	if strings.TrimSpace(s.Path) == "" {
		return func() {}, nil
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(s.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open project registry lock: %w", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			_ = file.Close()
			return nil, err
		}
		locked, err := tryProjectRegistryLock(file)
		if err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("lock project registry: %w", err)
		}
		if locked {
			return func() { _ = file.Close() }, nil
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = file.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func (s projectRegistryStore) Load(ctx context.Context) (projectRegistry, error) {
	if strings.TrimSpace(s.Path) == "" {
		return projectRegistry{SchemaVersion: projectRegistrySchemaVersion}, nil
	}
	// If neither the registry nor its directory exists yet, avoid creating
	// directories or lock files on a pure read.
	if _, err := os.Lstat(s.Path); errors.Is(err, os.ErrNotExist) {
		return projectRegistry{SchemaVersion: projectRegistrySchemaVersion}, nil
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return projectRegistry{}, err
	}
	defer unlock()
	return s.loadUnlocked()
}

func (s projectRegistryStore) loadUnlocked() (projectRegistry, error) {
	if strings.TrimSpace(s.Path) == "" {
		return projectRegistry{SchemaVersion: projectRegistrySchemaVersion}, nil
	}
	info, err := os.Lstat(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return projectRegistry{SchemaVersion: projectRegistrySchemaVersion}, nil
	}
	if err != nil {
		return projectRegistry{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return projectRegistry{}, errors.New("project registry must be a regular file")
	}
	data, err := os.ReadFile(s.Path)
	if err != nil {
		return projectRegistry{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var registry projectRegistry
	if err := decoder.Decode(&registry); err != nil {
		return projectRegistry{}, fmt.Errorf("%w: decode: %v", errRegistryCorrupt, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return projectRegistry{}, fmt.Errorf("%w: trailing JSON", errRegistryCorrupt)
	} else if !errors.Is(err, io.EOF) {
		return projectRegistry{}, fmt.Errorf("%w: decode trailing: %v", errRegistryCorrupt, err)
	}
	if registry.SchemaVersion != projectRegistrySchemaVersion {
		return projectRegistry{}, fmt.Errorf("%w: unsupported schema version %d", errRegistryCorrupt, registry.SchemaVersion)
	}
	return registry, nil
}

func (s projectRegistryStore) saveUnlocked(registry projectRegistry) error {
	if strings.TrimSpace(s.Path) == "" {
		return nil
	}
	registry.SchemaVersion = projectRegistrySchemaVersion
	if registry.Projects == nil {
		registry.Projects = []registeredProject{}
	}
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(s.Path), ".projects-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if err := temporary.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return replaceConfigFile(name, s.Path)
}

func (s projectRegistryStore) Record(ctx context.Context, directory string) error {
	if strings.TrimSpace(s.Path) == "" || strings.TrimSpace(directory) == "" {
		return nil
	}
	canonical, err := canonicalProjectPath(directory)
	if err != nil {
		return err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	registry, err := s.loadUnlocked()
	if err != nil {
		// Only repair a genuinely corrupted regular file; never wipe the
		// registry on transient I/O errors (such as EACCES or Windows locks)
		// and never follow or replace symlinks or directories.
		if !errors.Is(err, errRegistryCorrupt) {
			return err
		}
		info, statErr := os.Lstat(s.Path)
		if statErr != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return err
		}
		registry = projectRegistry{SchemaVersion: projectRegistrySchemaVersion}
	}
	updated := make([]registeredProject, 0, min(len(registry.Projects)+1, maxRegisteredProjects))
	updated = append(updated, registeredProject{Path: canonical, UpdatedAt: time.Now().UTC()})
	seen := map[string]struct{}{projectPathKey(canonical): {}}
	for _, entry := range registry.Projects {
		if len(updated) >= maxRegisteredProjects {
			break
		}
		path := strings.TrimSpace(entry.Path)
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		if resolved, err := canonicalProjectPath(path); err == nil {
			path = resolved
		} else {
			path = filepath.Clean(path)
		}
		key := projectPathKey(path)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		updated = append(updated, registeredProject{Path: path, UpdatedAt: entry.UpdatedAt})
	}
	registry.Projects = updated
	return s.saveUnlocked(registry)
}

func canonicalProjectPath(directory string) (string, error) {
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return filepath.Clean(resolved), nil
	}
	return filepath.Clean(absolute), nil
}

func projectPathKey(path string) string {
	cleaned := filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func sameDirectory(a, b string) bool {
	if infoA, errA := os.Stat(a); errA == nil {
		if infoB, errB := os.Stat(b); errB == nil {
			return os.SameFile(infoA, infoB)
		}
	}
	canonA, errA := canonicalProjectPath(a)
	canonB, errB := canonicalProjectPath(b)
	if errA != nil || errB != nil {
		return false
	}
	return projectPathKey(canonA) == projectPathKey(canonB)
}

func expandHomePath(value string) string {
	if value == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return value
	}
	if strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, value[2:])
		}
	}
	return value
}

func isBareProjectIdentifier(value string) bool {
	return value != "" &&
		value != "." &&
		value != ".." &&
		!strings.HasPrefix(value, "~") &&
		!strings.ContainsAny(value, `/\`) &&
		!filepath.IsAbs(value)
}

// mcpProjectSummary describes one linked local SoftPractice project discovered
// from .softpractice/project.json without calling the network.
type mcpProjectSummary struct {
	Path              string `json:"path"`
	ProjectID         string `json:"project_id"`
	WorkspaceID       string `json:"workspace_id"`
	AssignmentID      string `json:"assignment_id,omitempty"`
	AssignmentVersion int    `json:"assignment_version,omitempty"`
	Source            string `json:"source"`
}

// inspectLinkedProjectDir checks whether directory itself is the root of a
// linked SoftPractice Git repository using cheap local filesystem checks.
func inspectLinkedProjectDir(directory, source string) (mcpProjectSummary, bool) {
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() {
		return mcpProjectSummary{}, false
	}
	if _, err := os.Stat(filepath.Join(directory, ".git")); err != nil {
		return mcpProjectSummary{}, false
	}
	link, err := learnercli.LoadProjectLink(directory)
	if err != nil {
		return mcpProjectSummary{}, false
	}
	canonical, err := canonicalProjectPath(directory)
	if err != nil {
		canonical = filepath.Clean(directory)
	}
	return mcpProjectSummary{
		Path:              canonical,
		ProjectID:         link.ProjectID,
		WorkspaceID:       link.WorkspaceID,
		AssignmentID:      link.AssignmentID,
		AssignmentVersion: link.AssignmentVersion,
		Source:            source,
	}, true
}

// gitTopLevel returns the Git working-tree root containing directory without
// requiring a committed HEAD or running a full `git status` scan.
func gitTopLevel(ctx context.Context, directory string) (string, error) {
	args := []string{"rev-parse", "--show-toplevel"}
	if strings.TrimSpace(directory) != "" {
		args = append([]string{"-C", directory}, args...)
	}
	output, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return "", errNotGitRepository
	}
	return filepath.Clean(strings.TrimSpace(string(output))), nil
}

// inspectLinkedProjectRoot resolves directory (which may be a subdirectory of
// a Git repository, even with an unborn HEAD) to its repository root if it is
// linked to SoftPractice.
func inspectLinkedProjectRoot(ctx context.Context, directory, source string) (mcpProjectSummary, bool) {
	topLevel, err := gitTopLevel(ctx, directory)
	if err != nil {
		return mcpProjectSummary{}, false
	}
	return inspectLinkedProjectDir(topLevel, source)
}

// scanImmediateLinkedProjects inspects direct non-hidden subdirectories of
// parent for linked SoftPractice projects. It uses a single Lstat per folder
// before reading metadata, so scanning a large parent directory stays fast.
func scanImmediateLinkedProjects(parent, source string) []mcpProjectSummary {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}
	var found []mcpProjectSummary
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !entry.IsDir() {
			continue
		}
		child := filepath.Join(parent, name)
		if _, err := os.Lstat(filepath.Join(child, ".softpractice", "project.json")); err != nil {
			continue
		}
		if summary, ok := inspectLinkedProjectDir(child, source); ok {
			found = append(found, summary)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found
}

func (s *mcpServer) currentWorkDir() string {
	if s.workDir != nil {
		if dir, err := s.workDir(); err == nil && strings.TrimSpace(dir) != "" {
			return dir
		}
	}
	if dir, err := os.Getwd(); err == nil {
		return dir
	}
	return ""
}

func (s *mcpServer) registeredProjects(ctx context.Context) []mcpProjectSummary {
	store, ok := projectRegistryStoreFromConfig(s.baseSettings.Config)
	if !ok {
		return nil
	}
	lockCtx, cancel := context.WithTimeout(ctx, projectRegistryLockTimeout)
	defer cancel()
	registry, err := store.Load(lockCtx)
	if err != nil {
		return nil
	}
	var found []mcpProjectSummary
	seen := make(map[string]struct{}, len(registry.Projects))
	for _, entry := range registry.Projects {
		if strings.TrimSpace(entry.Path) == "" {
			continue
		}
		summary, ok := inspectLinkedProjectDir(entry.Path, "registry")
		if !ok {
			continue
		}
		key := projectPathKey(summary.Path)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		found = append(found, summary)
	}
	return found
}

func (s *mcpServer) discoverProjects(ctx context.Context, extraDirectory string) ([]mcpProjectSummary, error) {
	if s.pinnedProject != "" {
		if summary, ok := inspectLinkedProjectRoot(ctx, s.pinnedProject, "pinned"); ok {
			return []mcpProjectSummary{summary}, nil
		}
		return []mcpProjectSummary{}, nil
	}
	var results []mcpProjectSummary
	seen := map[string]struct{}{}
	appendUnique := func(items ...mcpProjectSummary) {
		for _, item := range items {
			key := projectPathKey(item.Path)
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			results = append(results, item)
		}
	}
	if dir := strings.TrimSpace(extraDirectory); dir != "" {
		resolved, err := s.resolveDirectoryPath(dir)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return nil, mcpFailure("project_not_found", fmt.Sprintf(text(ctx,
				"Папка не найдена: %s",
				"Directory not found: %s"), resolved))
		}
		if !info.IsDir() {
			return nil, mcpFailure("project_not_found", fmt.Sprintf(text(ctx,
				"Путь не является папкой: %s",
				"Path is not a directory: %s"), resolved))
		}
		if summary, ok := inspectLinkedProjectRoot(ctx, resolved, "directory"); ok {
			appendUnique(summary)
		} else {
			appendUnique(scanImmediateLinkedProjects(resolved, "subfolder")...)
		}
		return results, nil
	}
	if cwd := s.currentWorkDir(); cwd != "" {
		if summary, ok := inspectLinkedProjectRoot(ctx, cwd, "cwd"); ok {
			appendUnique(summary)
		} else {
			appendUnique(scanImmediateLinkedProjects(cwd, "subfolder")...)
		}
	}
	appendUnique(s.registeredProjects(ctx)...)
	return results, nil
}

func (s *mcpServer) resolveDirectoryPath(raw string) (string, error) {
	expanded := expandHomePath(strings.TrimSpace(raw))
	if filepath.IsAbs(expanded) {
		return filepath.Clean(expanded), nil
	}
	if cwd := s.currentWorkDir(); cwd != "" {
		return filepath.Clean(filepath.Join(cwd, expanded)), nil
	}
	return filepath.Abs(expanded)
}

// resolveProject picks the lesson project directory for one MCP call:
//  1. Startup --project pin (cannot be overridden; never probes outside the pin).
//  2. Explicit project tool argument (relative/absolute path, or matching
//     known project_id / folder name).
//  3. Current working directory if it is inside a linked SoftPractice repo.
//  4. Immediate subfolders of cwd (auto-selected when exactly one exists).
//  5. CLI saved project registry (auto-selected when exactly one exists).
func (s *mcpServer) resolveProject(ctx context.Context, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if s.pinnedProject != "" {
		return s.resolvePinnedProject(ctx, requested)
	}

	if requested != "" {
		return s.resolveExplicitProject(ctx, requested)
	}

	if cwd := s.currentWorkDir(); cwd != "" {
		if summary, ok := inspectLinkedProjectRoot(ctx, cwd, "cwd"); ok {
			return summary.Path, nil
		}
		children := scanImmediateLinkedProjects(cwd, "subfolder")
		if len(children) == 1 {
			return children[0].Path, nil
		}
		if len(children) > 1 {
			return "", s.ambiguousProjectError(ctx, children)
		}
	}

	registered := s.registeredProjects(ctx)
	if len(registered) == 1 {
		return registered[0].Path, nil
	}
	if len(registered) > 1 {
		return "", s.ambiguousProjectError(ctx, registered)
	}

	return "", &mcpToolError{
		Code: "project_not_found",
		Message: text(ctx,
			"Проект урока не найден в текущей папке и среди сохранённых проектов.",
			"No linked lesson project was found in the current directory or saved projects."),
		Action: text(ctx,
			"Скачайте проект командой `softpractice starter` (или восстановите через `softpractice project restore`), либо передайте путь к папке проекта в параметре `project`.",
			"Download a project with `softpractice starter` (or restore one with `softpractice project restore`), or pass the lesson folder path in the `project` argument."),
	}
}

// resolvePinnedProject validates requested strictly against s.pinnedProject
// without running git or directory scans on any path outside the pin.
func (s *mcpServer) resolvePinnedProject(ctx context.Context, requested string) (string, error) {
	if requested == "" {
		return s.pinnedProject, nil
	}
	pinnedCanon, err := canonicalProjectPath(s.pinnedProject)
	if err != nil {
		return "", s.pinnedConflictError(ctx, requested)
	}
	pinnedSummary, pinnedLinked := inspectLinkedProjectRoot(ctx, s.pinnedProject, "pinned")
	if isBareProjectIdentifier(requested) {
		if requested == filepath.Base(pinnedCanon) ||
			(pinnedLinked && (requested == pinnedSummary.ProjectID || requested == filepath.Base(pinnedSummary.Path))) {
			return s.pinnedProject, nil
		}
	}
	candidate, err := s.resolveDirectoryPath(requested)
	if err != nil {
		return "", s.pinnedConflictError(ctx, requested)
	}
	if sameDirectory(candidate, pinnedCanon) {
		return s.pinnedProject, nil
	}
	if pinnedLinked && sameDirectory(candidate, pinnedSummary.Path) {
		return s.pinnedProject, nil
	}
	return "", s.pinnedConflictError(ctx, requested)
}

func (s *mcpServer) resolveExplicitProject(ctx context.Context, requested string) (string, error) {
	bare := isBareProjectIdentifier(requested)
	resolved, resolveErr := s.resolveDirectoryPath(requested)

	if bare {
		// For a bare single-segment name (such as a project_id or subfolder
		// name), only treat cwd/<name> as a match if it is itself a linked
		// project root or contains linked projects — never by walking up into
		// cwd's enclosing repository.
		if resolveErr == nil {
			if info, statErr := os.Stat(resolved); statErr == nil && info.IsDir() {
				if summary, ok := inspectLinkedProjectDir(resolved, "explicit"); ok {
					return summary.Path, nil
				}
				children := scanImmediateLinkedProjects(resolved, "subfolder")
				if len(children) == 1 {
					return children[0].Path, nil
				}
				if len(children) > 1 {
					return "", s.ambiguousProjectError(ctx, children)
				}
			}
		}
		if matched, matchedErr, found := s.matchKnownProject(ctx, requested); found {
			return matched, matchedErr
		}
		if resolveErr == nil {
			if info, statErr := os.Stat(resolved); statErr == nil {
				if !info.IsDir() {
					return "", mcpFailure("project_not_found", fmt.Sprintf(text(ctx,
						"Путь не является папкой: %s",
						"Path is not a directory: %s"), resolved))
				}
				if canon, err := canonicalProjectPath(resolved); err == nil {
					return canon, nil
				}
				return resolved, nil
			}
		}
		return "", s.projectNotFoundError(ctx, requested)
	}

	if resolveErr == nil {
		if info, statErr := os.Stat(resolved); statErr == nil {
			if !info.IsDir() {
				return "", mcpFailure("project_not_found", fmt.Sprintf(text(ctx,
					"Путь не является папкой: %s",
					"Path is not a directory: %s"), resolved))
			}
			// If the learner passed a parent folder containing lesson projects,
			// help the agent pick one instead of failing with a vague Git error.
			if summary, ok := inspectLinkedProjectRoot(ctx, resolved, "explicit"); ok {
				return summary.Path, nil
			}
			children := scanImmediateLinkedProjects(resolved, "subfolder")
			if len(children) == 1 {
				return children[0].Path, nil
			}
			if len(children) > 1 {
				return "", s.ambiguousProjectError(ctx, children)
			}
			if canon, err := canonicalProjectPath(resolved); err == nil {
				return canon, nil
			}
			return resolved, nil
		}
	}

	return "", s.projectNotFoundError(ctx, requested)
}

func (s *mcpServer) matchKnownProject(ctx context.Context, requested string) (string, error, bool) {
	known, _ := s.discoverProjects(ctx, "")
	var matches []mcpProjectSummary
	for _, item := range known {
		if item.ProjectID == requested || filepath.Base(item.Path) == requested {
			matches = append(matches, item)
		}
	}
	if len(matches) == 1 {
		return matches[0].Path, nil, true
	}
	if len(matches) > 1 {
		return "", s.ambiguousProjectError(ctx, matches), true
	}
	return "", nil, false
}

func (s *mcpServer) projectNotFoundError(ctx context.Context, requested string) error {
	return &mcpToolError{
		Code: "project_not_found",
		Message: fmt.Sprintf(text(ctx,
			"Папка проекта урока не найдена: %s",
			"Lesson project folder not found: %s"), requested),
		Action: text(ctx,
			"Проверьте путь к папке проекта или вызовите инструмент `projects`, чтобы посмотреть доступные проекты.",
			"Check the project folder path or call the `projects` tool to list available projects."),
	}
}

func (s *mcpServer) pinnedConflictError(ctx context.Context, requested string) error {
	return &mcpToolError{
		Code: "project_pinned",
		Message: fmt.Sprintf(text(ctx,
			"Этот MCP-сервер закреплён за проектом %s (через --project) и не может переключиться на %s.",
			"This MCP server is pinned to %s (via --project) and cannot switch to %s."), s.pinnedProject, requested),
		Action: text(ctx,
			"Уберите флаг `--project` из настроек MCP-клиента, чтобы работать с несколькими проектами, или вызовите инструмент без параметра `project`.",
			"Remove the `--project` flag from the MCP client configuration to work with multiple projects, or call the tool without `project`."),
	}
}

func (s *mcpServer) ambiguousProjectError(ctx context.Context, candidates []mcpProjectSummary) error {
	return &mcpToolError{
		Code: "project_ambiguous",
		Message: text(ctx,
			"Найдено несколько проектов урока; нужно указать, с каким работать.",
			"Multiple lesson projects were found; specify which one to use."),
		Action: text(ctx,
			"Передайте нужный путь из поля `projects` в параметре `project` (или уточните у ученика, над каким проектом работаем).",
			"Pass the desired path from the `projects` field in the `project` argument (or ask the learner which project to work on)."),
		Projects: candidates,
	}
}
