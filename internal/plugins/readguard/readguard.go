package readguard

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vitalvas/claudecode-filter/internal/hook"
	"github.com/vitalvas/claudecode-filter/internal/marker"
	"github.com/vitalvas/gokit/xstrings"
)

// extreadMarker is the marker that grants reads outside the project. It is
// created by the sandbox plugin when the user says "ok allow rootread", so the
// name must match sandbox's marker. When present, external reads are allowed
// outright rather than prompting per file.
const extreadMarker = "allow-rootread"

type rule struct {
	pattern   string
	matchFull bool
	reason    string
}

var blockedPatterns = []rule{
	{pattern: "*.key", reason: "reading *.key files is not allowed"},
	{pattern: ".env", reason: "reading .env files is not allowed"},
	{pattern: ".env.*", reason: "reading .env files is not allowed"},
	{pattern: fmt.Sprintf("%s*", marker.Prefix), reason: "reading marker files is not allowed"},
	{pattern: "id_rsa*", reason: "reading private key files is not allowed"},
	{pattern: "id_ecdsa*", reason: "reading private key files is not allowed"},
	{pattern: "id_ed25519*", reason: "reading private key files is not allowed"},
}

var allowedPatterns = []string{
	"*.pub",
}

type blockedDir struct {
	path         string
	allowProject bool
	beforeAllow  bool
}

func allowedReadDirs() []string {
	var dirs []string

	home := os.Getenv("HOME")
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".cargo", "registry", "src"),
			filepath.Join(home, ".claude"),
			filepath.Join(home, ".rustup"),
		)
	}

	out, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err == nil {
		if dir := strings.TrimSpace(string(out)); dir != "" {
			dirs = append(dirs, dir)
		}
	}

	uid := fmt.Sprintf("%d", os.Getuid())
	dirs = append(dirs, filepath.Join("/private/tmp", fmt.Sprintf("claude-%s", uid)))

	return dirs
}

// New creates the readguard middleware.
func New() hook.Middleware {
	blockedDirs := blockedDirectories()
	allowedDirs := allowedReadDirs()

	return func(next hook.Handler) hook.Handler {
		return func(input hook.Input) *hook.Result {
			if input.HookEventName == hook.EventPreToolUse || input.HookEventName == hook.EventPermissionRequest {
				if input.ToolName == "Read" {
					if result := handleRead(input, blockedDirs, allowedDirs); result != nil {
						return result
					}
				}

				if input.ToolName == "Bash" {
					if result := handleBashCd(input); result != nil {
						return result
					}
				}
			}

			return next(input)
		}
	}
}

func blockedDirectories() []blockedDir {
	home := os.Getenv("HOME")

	dirs := []blockedDir{
		{path: filepath.Join(home, ".claude", "plans"), beforeAllow: true},
		{path: filepath.Join(home, ".claude", "projects"), beforeAllow: true},
		{path: filepath.Join(home, ".ssh")},
	}

	defaultGoPath := filepath.Join(home, "go")
	if goPath := os.Getenv("GOPATH"); goPath != "" && goPath != defaultGoPath {
		dirs = append(dirs, blockedDir{path: defaultGoPath})
	}

	if goPath := os.Getenv("GOPATH"); goPath != "" {
		dirs = append(dirs, blockedDir{
			path:         filepath.Join(goPath, "src"),
			allowProject: true,
		})
	}

	return dirs
}

func handleRead(input hook.Input, blockedDirs []blockedDir, allowedDirs []string) *hook.Result {
	var readInput hook.ReadToolInput
	if err := json.Unmarshal(input.ToolInput, &readInput); err != nil {
		return nil
	}

	filePath := expandHome(readInput.FilePath)
	base := filepath.Base(filePath)

	if isOwnSessionFile(filePath, input.CWD) {
		return allowResult(input.HookEventName)
	}

	projectsDir := filepath.Join(os.Getenv("HOME"), ".claude", "projects")

	for _, dir := range blockedDirs {
		if dir.beforeAllow && isUnderDir(filePath, dir.path) {
			reason := fmt.Sprintf("reading files under %s is not allowed", dir.path)
			if dir.path == projectsDir && isMemoryPath(filePath, projectsDir) {
				reason = fmt.Sprintf("%s; use mcp-shared-memory when available", reason)
			}

			return denyResult(input.HookEventName, withAgentsHint(reason, input.CWD))
		}
	}

	if isAllowed(base) {
		return nil
	}

	for _, dir := range blockedDirs {
		if !isUnderDir(filePath, dir.path) {
			continue
		}

		if dir.allowProject && input.CWD != "" && isUnderDir(filePath, input.CWD) {
			continue
		}

		if dir.allowProject {
			if input.CWD != "" && marker.Exists(input.CWD, extreadMarker) {
				return allowResult(input.HookEventName)
			}

			return denyResult(input.HookEventName, fmt.Sprintf("reading files under %s outside project is not allowed", dir.path))
		}

		return denyResult(input.HookEventName, fmt.Sprintf("reading files under %s is not allowed", dir.path))
	}

	for _, r := range blockedPatterns {
		target := base
		if r.matchFull {
			target = filePath
		}

		matched, err := xstrings.GlobMatch(r.pattern, target)
		if err != nil {
			continue
		}

		if matched {
			return denyResult(input.HookEventName, r.reason)
		}
	}

	for _, dir := range allowedDirs {
		if isUnderDir(filePath, dir) || filePath == dir {
			return nil
		}
	}

	if input.CWD != "" && !isUnderDir(filePath, input.CWD) {
		if marker.Exists(input.CWD, extreadMarker) {
			return allowResult(input.HookEventName)
		}

		return denyResult(input.HookEventName, "reading files outside the project directory is not allowed")
	}

	return nil
}

// handleBashCd gates Bash commands that operate on a directory outside the
// current project, either by `cd` or by `git -C` / `git --git-dir=` /
// `git --work-tree=`. Such a command would otherwise execute against another
// repository (e.g. an agent worktree) without going through the read guard.
func handleBashCd(input hook.Input) *hook.Result {
	if input.CWD == "" {
		return nil
	}

	var bashInput hook.BashToolInput
	if err := json.Unmarshal(input.ToolInput, &bashInput); err != nil {
		return nil
	}

	projectRoot := input.CWD
	if root := gitRoot(input.CWD); root != "" {
		projectRoot = root
	}

	for _, target := range externalDirTargets(bashInput.Command) {
		if !filepath.IsAbs(target) {
			continue
		}

		if isUnderDir(target, projectRoot) || target == projectRoot {
			continue
		}

		if marker.Exists(input.CWD, extreadMarker) {
			return allowResult(input.HookEventName)
		}

		return denyResult(input.HookEventName, fmt.Sprintf("accessing %s outside project is not allowed", target))
	}

	return nil
}

// externalDirTargets returns the directory arguments of every `cd` invocation
// and every `git -C` / `git --git-dir=` / `git --work-tree=` flag in a command,
// splitting on the common shell separators that chain commands.
func externalDirTargets(command string) []string {
	var targets []string

	segments := strings.FieldsFunc(command, func(r rune) bool {
		return r == ';' || r == '&' || r == '|' || r == '\n'
	})

	for _, segment := range segments {
		fields := strings.Fields(segment)

		targets = append(targets, gitDirTargets(fields)...)

		if len(fields) >= 2 && fields[0] == "cd" {
			targets = append(targets, expandHome(strings.Trim(fields[1], `"'`)))
		}
	}

	return targets
}

// gitDirTargets extracts directory arguments from a git command's path flags:
// `git -C <path>`, `git --git-dir=<path>`, and `git --work-tree=<path>`.
func gitDirTargets(fields []string) []string {
	if len(fields) == 0 || fields[0] != "git" {
		return nil
	}

	var targets []string

	for i := 1; i < len(fields); i++ {
		field := fields[i]

		switch {
		case field == "-C" && i+1 < len(fields):
			targets = append(targets, expandHome(strings.Trim(fields[i+1], `"'`)))
			i++
		case strings.HasPrefix(field, "--git-dir="):
			targets = append(targets, expandHome(strings.Trim(strings.TrimPrefix(field, "--git-dir="), `"'`)))
		case strings.HasPrefix(field, "--work-tree="):
			targets = append(targets, expandHome(strings.Trim(strings.TrimPrefix(field, "--work-tree="), `"'`)))
		}
	}

	return targets
}

// gitRoot walks up from dir until it finds a directory containing a .git
// entry and returns that directory, or "" if none is found.
func gitRoot(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}

		dir = parent
	}
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// isOwnSessionFile reports whether path is a Claude Code session file of the
// current project: the session transcript ~/.claude/projects/<encoded cwd>/<session>.jsonl
// or a tool-result/subagent output file under <session>/{tool-results,subagents}/<file>.
// Claude Code encodes the project dir by replacing every non-alphanumeric
// character of the cwd with '-'. Only these exact shapes are exempt from the
// ~/.claude/projects block; memory and other projects stay blocked.
func isOwnSessionFile(path, cwd string) bool {
	home := os.Getenv("HOME")
	if home == "" || cwd == "" {
		return false
	}

	projectDir := filepath.Join(home, ".claude", "projects", nonAlnum.ReplaceAllString(cwd, "-"))

	rel, err := filepath.Rel(projectDir, filepath.Clean(path))
	if err != nil {
		return false
	}

	parts := strings.Split(rel, string(filepath.Separator))

	if parts[0] == ".." {
		return false
	}

	if len(parts) == 1 {
		return strings.HasSuffix(parts[0], ".jsonl")
	}

	return len(parts) == 3 && (parts[1] == "tool-results" || parts[1] == "subagents")
}

func isAllowed(base string) bool {
	for _, pattern := range allowedPatterns {
		matched, err := xstrings.GlobMatch(pattern, base)
		if err != nil {
			continue
		}

		if matched {
			return true
		}
	}

	return false
}

// withAgentsHint appends the contents of the project's AGENTS.md to the deny
// reason, but only when that file exists in the project root (cwd). It is used
// to steer a trapped agent back to the project's own guidance.
func withAgentsHint(reason, cwd string) string {
	if cwd == "" {
		return reason
	}

	data, err := os.ReadFile(filepath.Join(cwd, "AGENTS.md"))
	if err != nil {
		return reason
	}

	return fmt.Sprintf("%s\n\n%s", reason, data)
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		home := os.Getenv("HOME")
		if home != "" {
			return filepath.Join(home, path[2:])
		}
	}

	return path
}

func isUnderDir(filePath, dir string) bool {
	rel, err := filepath.Rel(dir, filePath)
	if err != nil {
		return false
	}

	return len(rel) > 0 && !strings.HasPrefix(rel, "..")
}

// isMemoryPath reports whether a path blocked under ~/.claude/projects is a
// memory file: a project's memory/ subtree or its MEMORY.md index. Only these
// get steered to mcp-shared-memory; transcripts and tool-results do not.
func isMemoryPath(filePath, projectsDir string) bool {
	rel, err := filepath.Rel(projectsDir, filePath)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}

	parts := strings.Split(rel, string(filepath.Separator))
	// parts[0] is the encoded project dir; the memory tail follows it.
	return len(parts) >= 2 && (parts[1] == "memory" || parts[1] == "MEMORY.md")
}

func allowResult(event string) *hook.Result {
	if event == hook.EventPermissionRequest {
		return permissionRequestResult(hook.PermissionAllow, "")
	}

	return preToolUseResult(hook.PermissionAllow, "")
}

func denyResult(event, reason string) *hook.Result {
	if event == hook.EventPermissionRequest {
		return permissionRequestResult(hook.PermissionDeny, reason)
	}

	return preToolUseResult(hook.PermissionDeny, reason)
}

func preToolUseResult(decision, reason string) *hook.Result {
	output := hook.PreToolUseOutputWrapper{
		HookSpecificOutput: hook.PreToolUseOutput{
			HookEventName:            hook.EventPreToolUse,
			PermissionDecision:       decision,
			PermissionDecisionReason: reason,
		},
	}

	data, err := json.Marshal(output)
	if err != nil {
		return &hook.Result{
			Stderr:   reason,
			ExitCode: 2,
		}
	}

	return &hook.Result{
		Stdout: string(data),
	}
}

func permissionRequestResult(decision, reason string) *hook.Result {
	output := hook.PermissionRequestOutputWrapper{
		HookSpecificOutput: hook.PermissionRequestOutput{
			HookEventName: hook.EventPermissionRequest,
			Decision: hook.PermissionDecision{
				Behavior: decision,
			},
		},
	}

	data, err := json.Marshal(output)
	if err != nil {
		return &hook.Result{
			Stderr:   reason,
			ExitCode: 2,
		}
	}

	return &hook.Result{
		Stdout: string(data),
	}
}
