package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vitalvas/claudecode-filter/internal/hook"
	"github.com/vitalvas/claudecode-filter/internal/marker"
	"github.com/vitalvas/claudecode-filter/internal/plugins/writeguard"
)

func setupGitRepo(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))

	return dir
}

func TestSandbox(t *testing.T) {
	h := hook.BuildChain(New())
	home := os.Getenv("HOME")
	gitRoot := setupGitRepo(t)

	t.Run("allows read in workspace", func(t *testing.T) {
		toolInput, _ := json.Marshal(hook.ReadToolInput{
			FilePath: filepath.Join(home, "workspace", "project", "main.go"),
		})
		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           gitRoot,
			ToolName:      "Read",
			ToolInput:     toolInput,
		})

		assert.Nil(t, result)
	})

	t.Run("denies read outside workspace", func(t *testing.T) {
		toolInput, _ := json.Marshal(hook.ReadToolInput{
			FilePath: "/etc/passwd",
		})
		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           gitRoot,
			ToolName:      "Read",
			ToolInput:     toolInput,
		})

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionDeny, output.HookSpecificOutput.PermissionDecision)
		assert.Contains(t, output.HookSpecificOutput.PermissionDecisionReason, "sandbox")
	})

	t.Run("denies /tmp with specific message", func(t *testing.T) {
		toolInput, _ := json.Marshal(hook.ReadToolInput{
			FilePath: "/tmp/somefile",
		})
		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           gitRoot,
			ToolName:      "Read",
			ToolInput:     toolInput,
		})

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionDeny, output.HookSpecificOutput.PermissionDecision)
		assert.Contains(t, output.HookSpecificOutput.PermissionDecisionReason, "/tmp")
		assert.Contains(t, output.HookSpecificOutput.PermissionDecisionReason, ".tmp/")
	})

	t.Run("denies Write outside workspace", func(t *testing.T) {
		toolInput, _ := json.Marshal(map[string]string{"file_path": "/etc/hosts", "content": "test"})
		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           gitRoot,
			ToolName:      "Write",
			ToolInput:     toolInput,
		})

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionDeny, output.HookSpecificOutput.PermissionDecision)
	})

	t.Run("denies Bash with absolute path outside workspace", func(t *testing.T) {
		toolInput, _ := json.Marshal(hook.BashToolInput{Command: "cat /etc/passwd"})
		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           gitRoot,
			ToolName:      "Bash",
			ToolInput:     toolInput,
		})

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionDeny, output.HookSpecificOutput.PermissionDecision)
	})

	t.Run("allows Bash without absolute path", func(t *testing.T) {
		toolInput, _ := json.Marshal(hook.BashToolInput{Command: "go test ./..."})
		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           gitRoot,
			ToolName:      "Bash",
			ToolInput:     toolInput,
		})

		assert.Nil(t, result)
	})

	t.Run("denies multiline Bash command", func(t *testing.T) {
		toolInput, _ := json.Marshal(hook.BashToolInput{Command: "echo one\necho two"})
		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           gitRoot,
			ToolName:      "Bash",
			ToolInput:     toolInput,
		})

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionDeny, output.HookSpecificOutput.PermissionDecision)
		assert.Contains(t, output.HookSpecificOutput.PermissionDecisionReason, "multiline")
	})

	t.Run("allows after marker set", func(t *testing.T) {
		markerRoot := setupGitRepo(t)

		h(hook.Input{
			HookEventName: hook.EventUserPromptSubmit,
			CWD:           markerRoot,
			Prompt:        "ok allow rootread",
		})

		toolInput, _ := json.Marshal(hook.ReadToolInput{FilePath: "/etc/hosts"})
		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           markerRoot,
			ToolName:      "Read",
			ToolInput:     toolInput,
		})

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionAllow, output.HookSpecificOutput.PermissionDecision)
	})

	t.Run("marker is not consumed", func(t *testing.T) {
		markerRoot := setupGitRepo(t)
		require.NoError(t, marker.Create(markerRoot, markerName, "1"))

		toolInput, _ := json.Marshal(hook.ReadToolInput{FilePath: "/etc/hosts"})

		result := h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           markerRoot,
			ToolName:      "Read",
			ToolInput:     toolInput,
		})
		require.NotNil(t, result)

		// Second call should also allow, not deny
		result = h(hook.Input{
			HookEventName: hook.EventPreToolUse,
			CWD:           markerRoot,
			ToolName:      "Read",
			ToolInput:     toolInput,
		})
		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionAllow, output.HookSpecificOutput.PermissionDecision)
	})

	t.Run("ignores non-PreToolUse events", func(t *testing.T) {
		toolInput, _ := json.Marshal(hook.ReadToolInput{FilePath: "/etc/passwd"})
		result := h(hook.Input{
			HookEventName: hook.EventPermissionRequest,
			CWD:           gitRoot,
			ToolName:      "Read",
			ToolInput:     toolInput,
		})

		assert.Nil(t, result)
	})
}

func TestExtractBashPath(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    string
	}{
		{name: "absolute path", command: "cat /etc/passwd", want: "/etc/passwd"},
		{name: "flag then path", command: "ls -la /var/log", want: "/var/log"},
		{name: "relative path", command: "cat file.go", want: ""},
		{name: "no path", command: "go test ./...", want: ""},
		{name: "heredoc with absolute path in body", command: "git commit --file=- <<'EOF'\nfeat: add /etc/config support\nEOF", want: ""},
		{name: "heredoc with EOF marker", command: "git commit -m \"$(cat <<'EOF'\nsome message\nEOF\n)\"", want: ""},
		{name: "path inside double quotes", command: "git commit -m \"feat: add /oauth2/v1/groups endpoint\"", want: ""},
		{name: "path inside single quotes", command: "git commit -m 'feat: add /oauth2/v1/groups endpoint'", want: ""},
		{name: "empty", command: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, extractBashPath(tt.command))
		})
	}
}

func TestUsesBannedInterpreter(t *testing.T) {
	tests := []struct {
		command string
		want    bool
	}{
		{command: "perl -e 'print 1'", want: true},
		{command: "ruby script.rb", want: true},
		{command: "/usr/bin/perl -pi -e s/a/b/ f", want: true},
		{command: "perl5.34 x.pl", want: true},
		{command: "ruby3.2 -v", want: true},
		{command: "FOO=1 ruby x.rb", want: true},
		{command: "env perl x.pl", want: true},
		{command: "find . -name '*.go' | xargs perl -pi -e s/a/b/", want: true},
		{command: "cat f | ruby -ne 'puts $_'", want: true},
		{command: "sh -c \"perl -e 'print 1'\"", want: true},
		{command: "echo \"$(ruby -v)\"", want: true},
		{command: "echo `perl -v`", want: true},
		{command: "go test ./...", want: false},
		{command: "git commit -m \"feat: add ruby and perl detection\"", want: false},
		{command: "ls internal/perlish ruby_parser.go", want: false},
		{command: "grep -rn 'perl|ruby' .", want: true}, // strict: quoted text starting with perl/ruby is treated as a command
	}

	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			assert.Equal(t, tt.want, usesBannedInterpreter(tt.command))
		})
	}

	t.Run("handler denies even with rootread marker", func(t *testing.T) {
		root := setupGitRepo(t)
		marker.Create(root, markerName, "1")

		toolInput, _ := json.Marshal(hook.BashToolInput{Command: "perl -v"})
		result := handlePreToolUse(hook.Input{CWD: root, ToolName: "Bash", ToolInput: toolInput}, nil)

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionDeny, output.HookSpecificOutput.PermissionDecision)
		assert.Contains(t, output.HookSpecificOutput.PermissionDecisionReason, "perl and ruby")
		assert.True(t, marker.Exists(root, writeguard.ReadonlyMarker))
	})

	t.Run("full chain stays readonly after perl attempt", func(t *testing.T) {
		root := setupGitRepo(t)
		h := hook.BuildChain(New(), writeguard.New())

		perl, _ := json.Marshal(hook.BashToolInput{Command: "perl -v"})
		h(hook.Input{HookEventName: hook.EventPreToolUse, CWD: root, ToolName: "Bash", ToolInput: perl})

		next, _ := json.Marshal(hook.BashToolInput{Command: "go test ./..."})
		result := h(hook.Input{HookEventName: hook.EventPreToolUse, CWD: root, ToolName: "Bash", ToolInput: next})

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionDeny, output.HookSpecificOutput.PermissionDecision)
		assert.Contains(t, output.HookSpecificOutput.PermissionDecisionReason, "readonly")
	})

	t.Run("no readonly marker for allowed command", func(t *testing.T) {
		root := setupGitRepo(t)

		toolInput, _ := json.Marshal(hook.BashToolInput{Command: "go test ./..."})
		handlePreToolUse(hook.Input{CWD: root, ToolName: "Bash", ToolInput: toolInput}, nil)

		assert.False(t, marker.Exists(root, writeguard.ReadonlyMarker))
	})
}

func TestYakeProbe(t *testing.T) {
	const cwd = "/work/proj"

	modFile := "/work/go/pkg/mod/go.vitalvas.com/yake@v0.0.0-20261123203447-6538611f0b9c/internal/policy/golang.go"

	tests := []struct {
		name  string
		tool  string
		input any
		want  bool
	}{
		{name: "yake run", tool: "Bash", input: hook.BashToolInput{Command: "yake run"}, want: false},
		{name: "env then yake run", tool: "Bash", input: hook.BashToolInput{Command: "CGO_ENABLED=0 yake run"}, want: false},
		{name: "unrelated command", tool: "Bash", input: hook.BashToolInput{Command: "go test ./..."}, want: false},
		{name: "which yake", tool: "Bash", input: hook.BashToolInput{Command: "which yake"}, want: true},
		{name: "yake version", tool: "Bash", input: hook.BashToolInput{Command: "yake version"}, want: true},
		{name: "yake help flag", tool: "Bash", input: hook.BashToolInput{Command: "yake run --help"}, want: true},
		{name: "go version -m on binary", tool: "Bash", input: hook.BashToolInput{Command: "go version -m /work/go/bin/yake"}, want: true},
		{name: "find yake source", tool: "Bash", input: hook.BashToolInput{Command: "find / -path '*/yake/internal/policy/golang.go'"}, want: true},
		{name: "yake run chained with probe", tool: "Bash", input: hook.BashToolInput{Command: "yake run && which yake"}, want: true},
		{name: "read yake module source", tool: "Read", input: hook.ReadToolInput{FilePath: modFile}, want: true},
		{name: "grep yake module dir", tool: "Grep", input: map[string]string{"pattern": "isStandardTestFile", "path": "/work/go/pkg/mod/go.vitalvas.com/yake@v1.0.0"}, want: true},
		{name: "glob yake module", tool: "Glob", input: map[string]string{"pattern": "/work/go/pkg/mod/go.vitalvas.com/yake@*/**/*.go"}, want: true},
		{name: "read project file", tool: "Read", input: hook.ReadToolInput{FilePath: "/work/proj/yake.yaml"}, want: false},
		{name: "read relative file", tool: "Read", input: hook.ReadToolInput{FilePath: "docs/yake.md"}, want: false},
		{name: "grep text in project", tool: "Grep", input: map[string]string{"pattern": "yake"}, want: false},
		{name: "read other module", tool: "Read", input: hook.ReadToolInput{FilePath: "/work/go/pkg/mod/github.com/x/y@v1.0.0/a.go"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toolInput, err := json.Marshal(tt.input)
			require.NoError(t, err)

			assert.Equal(t, tt.want, yakeProbe(hook.Input{CWD: cwd, ToolName: tt.tool, ToolInput: toolInput}))
		})
	}

	t.Run("handler denies even with rootread marker", func(t *testing.T) {
		root := setupGitRepo(t)
		marker.Create(root, markerName, "1")

		toolInput, _ := json.Marshal(hook.BashToolInput{Command: "which yake"})
		result := handlePreToolUse(hook.Input{CWD: root, ToolName: "Bash", ToolInput: toolInput}, nil)

		require.NotNil(t, result)

		var output hook.PreToolUseOutputWrapper
		require.NoError(t, json.Unmarshal([]byte(result.Stdout), &output))
		assert.Equal(t, hook.PermissionDeny, output.HookSpecificOutput.PermissionDecision)
		assert.Contains(t, output.HookSpecificOutput.PermissionDecisionReason, "yake")
	})
}

func TestExpandHome(t *testing.T) {
	home := os.Getenv("HOME")

	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "tilde path", path: "~/workspace/project/file.go", want: filepath.Join(home, "workspace/project/file.go")},
		{name: "tilde only slash", path: "~/", want: home},
		{name: "absolute path unchanged", path: "/usr/local/bin/tool", want: "/usr/local/bin/tool"},
		{name: "relative path unchanged", path: "relative/path/file.go", want: "relative/path/file.go"},
		{name: "tilde without slash", path: "~user/file.go", want: "~user/file.go"},
		{name: "empty string", path: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, expandHome(tt.path))
		})
	}
}
