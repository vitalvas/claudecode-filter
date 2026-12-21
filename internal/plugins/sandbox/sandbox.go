package sandbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/vitalvas/claudecode-filter/internal/hook"
	"github.com/vitalvas/claudecode-filter/internal/marker"
	"github.com/vitalvas/claudecode-filter/internal/plugins/writeguard"
)

const markerName = "allow-rootread"

var allowedExceptions = []string{}

func allowedSandboxRoots() []string {
	var roots []string

	home := os.Getenv("HOME")
	if home != "" {
		roots = append(roots,
			filepath.Join(home, ".cargo", "registry", "src"),
			filepath.Join(home, ".claude"),
			filepath.Join(home, ".rustup"),
			filepath.Join(home, "workspace"),
		)
	}

	uid := fmt.Sprintf("%d", os.Getuid())
	roots = append(roots, filepath.Join("/private/tmp", fmt.Sprintf("claude-%s", uid)))

	return roots
}

// New creates the sandbox middleware.
func New() hook.Middleware {
	allowedRoots := allowedSandboxRoots()

	return func(next hook.Handler) hook.Handler {
		return func(input hook.Input) *hook.Result {
			switch input.HookEventName {
			case hook.EventPreToolUse:
				if result := handlePreToolUse(input, allowedRoots); result != nil {
					return result
				}
			case hook.EventUserPromptSubmit:
				handleUserPromptSubmit(input)
			}

			return next(input)
		}
	}
}

func handlePreToolUse(input hook.Input, allowedRoots []string) *hook.Result {
	if input.ToolName == "Bash" {
		var ti hook.BashToolInput
		if err := json.Unmarshal(input.ToolInput, &ti); err == nil {
			if strings.ContainsAny(ti.Command, "\n\r") {
				return denyPreToolUse("multiline shell commands are permanently blocked")
			}

			if usesBannedInterpreter(ti.Command) {
				if input.CWD != "" {
					marker.Create(input.CWD, writeguard.ReadonlyMarker, "1")
				}

				return denyPreToolUse("perl and ruby are permanently blocked. Readonly sandbox mode enabled")
			}
		}
	}

	if yakeProbe(input) {
		return denyPreToolUse("reverse engineering of yake is permanently blocked. Run only the yake commands the skills specify")
	}

	path := extractPath(input)
	if path == "" {
		return nil
	}

	if isAllowedPath(path, allowedRoots) {
		return nil
	}

	if isTmpPath(path) {
		return denyPreToolUse("The /tmp dir is prohibited. Use ${PROJECTROOT}/.tmp/ for it.")
	}

	if input.CWD != "" && isUnderDir(path, input.CWD) {
		return nil
	}

	if input.CWD != "" && marker.Exists(input.CWD, markerName) {
		return allowPreToolUse()
	}

	return denyPreToolUse(
		"accessing files outside sandbox is blocked. Say \"ok allow rootread\" to enable.",
	)
}

var (
	bannedInterpreterRe = regexp.MustCompile(`^(?:perl|ruby)[0-9.]*$`)
	// bannedInterpreterCmdRe finds perl/ruby in command position, including
	// inside quotes (sh -c "perl ...") and substitutions ("$(ruby ...)").
	bannedInterpreterCmdRe = regexp.MustCompile("(?:^|[;|&(`\"'])\\s*(?:[^\\s;|&()`\"']*/)?(?:perl|ruby)[0-9.]*(?:$|[\\s;|&)`\"'])")
)

// usesBannedInterpreter reports whether a shell command invokes perl or ruby,
// either in command position anywhere or as any unquoted word (env perl,
// xargs ruby, find -exec perl). Quoted prose mentioning them is not blocked.
func usesBannedInterpreter(command string) bool {
	if bannedInterpreterCmdRe.MatchString(command) {
		return true
	}

	isSep := func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(";|&()`<>", r) }

	for _, w := range strings.FieldsFunc(quotedStrings.ReplaceAllString(command, " "), isSep) {
		if bannedInterpreterRe.MatchString(filepath.Base(w)) {
			return true
		}
	}

	return false
}

var yakeProbeArgs = map[string]bool{
	"-h":        true,
	"--help":    true,
	"help":      true,
	"-v":        true,
	"--version": true,
	"version":   true,
}

// yakeProbe reports whether a tool call inspects yake instead of running it:
// any shell command mentioning yake other than a plain `yake <subcommand>`
// call, or a Read/Grep/Glob of a yake path outside the project.
func yakeProbe(input hook.Input) bool {
	var ti struct {
		Command  string `json:"command"`
		FilePath string `json:"file_path"`
		Path     string `json:"path"`
		Glob     string `json:"glob"`
		Pattern  string `json:"pattern"`
	}

	if err := json.Unmarshal(input.ToolInput, &ti); err != nil {
		return false
	}

	switch input.ToolName {
	case "Bash":
		return yakeShellProbe(ti.Command)
	case "Read", "Grep", "Glob":
		paths := []string{ti.FilePath, ti.Path, ti.Glob}
		if input.ToolName == "Glob" {
			paths = append(paths, ti.Pattern)
		}

		for _, p := range paths {
			p = expandHome(p)
			if !filepath.IsAbs(p) || (input.CWD != "" && isUnderDir(p, input.CWD)) {
				continue
			}

			if strings.Contains(strings.ToLower(p), "yake") {
				return true
			}
		}
	}

	return false
}

func yakeShellProbe(command string) bool {
	if !strings.Contains(strings.ToLower(command), "yake") {
		return false
	}

	words := strings.Fields(command)

	i := 0
	for i < len(words) && strings.Contains(words[i], "=") {
		i++
	}

	if i >= len(words) || words[i] != "yake" {
		return true
	}

	for _, w := range words[i+1:] {
		if yakeProbeArgs[w] || strings.Contains(strings.ToLower(w), "yake") {
			return true
		}
	}

	return false
}

func extractPath(input hook.Input) string {
	switch input.ToolName {
	case "Read", "Write", "Edit":
		var ti struct {
			FilePath string `json:"file_path"`
		}

		if err := json.Unmarshal(input.ToolInput, &ti); err != nil {
			return ""
		}

		return expandHome(ti.FilePath)
	case "Bash":
		var ti hook.BashToolInput
		if err := json.Unmarshal(input.ToolInput, &ti); err != nil {
			return ""
		}

		return extractBashPath(ti.Command)
	}

	return ""
}

var (
	heredocPattern = regexp.MustCompile(`<<-?\s*'?(\w+)'?[\s\S]*`)
	quotedStrings  = regexp.MustCompile(`"[^"]*"|'[^']*'`)
)

func extractBashPath(command string) string {
	cmd := heredocPattern.ReplaceAllString(command, "")
	cmd = quotedStrings.ReplaceAllString(cmd, "")
	args := strings.Fields(cmd)

	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}

		if filepath.IsAbs(arg) {
			return arg
		}
	}

	return ""
}

func isTmpPath(path string) bool {
	return strings.HasPrefix(path, "/tmp/") || path == "/tmp" ||
		strings.HasPrefix(path, "/private/tmp/") || path == "/private/tmp"
}

func isAllowedPath(path string, allowedRoots []string) bool {
	for _, root := range allowedRoots {
		if isUnderDir(path, root) || path == root {
			return true
		}
	}

	for _, exception := range allowedExceptions {
		if isUnderDir(path, exception) || path == exception {
			return true
		}
	}

	return false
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

var okAllowRootreadRe = regexp.MustCompile(`(?i)\bok\s+allow\s+rootread\b`)

func handleUserPromptSubmit(input hook.Input) {
	if !okAllowRootreadRe.MatchString(input.Prompt) {
		return
	}

	marker.Create(input.CWD, markerName, "1")
}

func allowPreToolUse() *hook.Result {
	output := hook.PreToolUseOutputWrapper{
		HookSpecificOutput: hook.PreToolUseOutput{
			HookEventName:      hook.EventPreToolUse,
			PermissionDecision: hook.PermissionAllow,
		},
	}

	data, err := json.Marshal(output)
	if err != nil {
		return nil
	}

	return &hook.Result{
		Stdout: string(data),
	}
}

func denyPreToolUse(reason string) *hook.Result {
	output := hook.PreToolUseOutputWrapper{
		HookSpecificOutput: hook.PreToolUseOutput{
			HookEventName:            hook.EventPreToolUse,
			PermissionDecision:       hook.PermissionDeny,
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
