package gitguard

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestContainsBlockedCommitHeader(t *testing.T) {
	tests := []struct {
		name       string
		command    string
		wantHeader string
		wantFound  bool
	}{
		{
			name:       "commit with Co-Authored-By",
			command:    "git commit -m \"$(cat <<'EOF'\nfeat: add feature\n\nCo-Authored-By: user <user@example.com>\nEOF\n)\"",
			wantHeader: "co-authored-by:",
			wantFound:  true,
		},
		{
			name:       "commit with lowercase co-authored-by",
			command:    "git commit -m 'fix: something\n\nco-authored-by: user <user@example.com>'",
			wantHeader: "co-authored-by:",
			wantFound:  true,
		},
		{
			name:       "commit with mixed case CO-AUTHORED-BY",
			command:    "git commit -m 'feat: thing\n\nCO-AUTHORED-BY: user <user@example.com>'",
			wantHeader: "co-authored-by:",
			wantFound:  true,
		},
		{
			name:       "commit with AI-assistant",
			command:    "git commit -m 'feat: add feature\n\nAI-assistant: Claude'",
			wantHeader: "ai-assistant:",
			wantFound:  true,
		},
		{
			name:       "commit with lowercase ai-assistant",
			command:    "git commit -m 'fix: something\n\nai-assistant: copilot'",
			wantHeader: "ai-assistant:",
			wantFound:  true,
		},
		{
			name:       "commit with mixed case AI-ASSISTANT",
			command:    "git commit -m 'feat: thing\n\nAI-ASSISTANT: Claude'",
			wantHeader: "ai-assistant:",
			wantFound:  true,
		},
		{
			name:      "commit without blocked headers",
			command:   "git commit -m 'feat: add new feature'",
			wantFound: false,
		},
		{
			name:      "empty command",
			command:   "",
			wantFound: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header, found := containsBlockedCommitHeader(tt.command)
			assert.Equal(t, tt.wantFound, found)

			if tt.wantFound {
				assert.Equal(t, tt.wantHeader, header)
			}
		})
	}
}

func TestDetectBlockedOps(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    []string
	}{
		{
			name:    "simple commit",
			command: "git commit -m 'test'",
			want:    []string{"commit"},
		},
		{
			name:    "simple push",
			command: "git push origin main",
			want:    []string{"push"},
		},
		{
			name:    "force push",
			command: "git push --force origin main",
			want:    []string{"push"},
		},
		{
			name:    "merge",
			command: "git merge feature-branch",
			want:    []string{"merge"},
		},
		{
			name:    "rebase",
			command: "git rebase main",
			want:    []string{"rebase"},
		},
		{
			name:    "cherry-pick",
			command: "git cherry-pick abc123",
			want:    []string{"cherry-pick"},
		},
		{
			name:    "revert",
			command: "git revert HEAD",
			want:    []string{"revert"},
		},
		{
			name:    "tag",
			command: "git tag v1.0.0",
			want:    []string{"tag"},
		},
		{
			name:    "commit and push chained",
			command: "git commit -m 'test' && git push",
			want:    []string{"commit", "push"},
		},
		{
			name:    "allowed: status",
			command: "git status",
			want:    nil,
		},
		{
			name:    "allowed: diff",
			command: "git diff",
			want:    nil,
		},
		{
			name:    "allowed: log",
			command: "git log --oneline",
			want:    nil,
		},
		{
			name:    "allowed: add",
			command: "git add .",
			want:    nil,
		},
		{
			name:    "allowed: reset",
			command: "git reset HEAD~1",
			want:    nil,
		},
		{
			name:    "allowed: restore",
			command: "git restore file.go",
			want:    nil,
		},
		{
			name:    "allowed: checkout",
			command: "git checkout main",
			want:    nil,
		},
		{
			name:    "allowed: fetch",
			command: "git fetch origin",
			want:    nil,
		},
		{
			name:    "allowed: stash",
			command: "git stash pop",
			want:    nil,
		},
		{
			name:    "allowed: clean",
			command: "git clean -fd",
			want:    nil,
		},
		{
			name:    "not git command",
			command: "go test ./...",
			want:    nil,
		},
		{
			name:    "empty command",
			command: "",
			want:    nil,
		},
		{
			name:    "git with flags before subcommand",
			command: "git -C /some/path commit -m 'test'",
			want:    []string{"commit"},
		},
		{
			name:    "commit after other command",
			command: "cd /path && git commit -m 'test'",
			want:    []string{"commit"},
		},
		{
			name:    "commit with amend",
			command: "git commit --amend",
			want:    []string{"commit"},
		},
		{
			name:    "stash push is not blocked",
			command: "git stash push -m 'wip'",
			want:    nil,
		},
		{
			name:    "stash pop is not blocked",
			command: "git stash pop",
			want:    nil,
		},
		{
			name:    "allowed: branch list",
			command: "git branch",
			want:    nil,
		},
		{
			name:    "allowed: branch -a",
			command: "git branch -a",
			want:    nil,
		},
		{
			name:    "allowed: branch verbose",
			command: "git branch -v",
			want:    nil,
		},
		{
			name:    "allowed: branch show-current",
			command: "git branch --show-current",
			want:    nil,
		},
		{
			name:    "allowed: branch delete with name",
			command: "git branch -d feature",
			want:    nil,
		},
		{
			name:    "allowed: branch --delete force with name",
			command: "git branch -D feature",
			want:    nil,
		},
		{
			name:    "allowed: switch existing",
			command: "git switch main",
			want:    nil,
		},
		{
			name:    "allowed: checkout existing branch",
			command: "git checkout main",
			want:    nil,
		},
		{
			name:    "allowed: worktree list",
			command: "git worktree list",
			want:    nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectBlockedOps(tt.command)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDetectGitCommand(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    bool
	}{
		{name: "git status", command: "git status", want: true},
		{name: "git log read-only", command: "git log --oneline", want: true},
		{name: "git with env prefix", command: "GIT_PAGER=cat git diff", want: true},
		{name: "git after chain", command: "go build ./... && git status", want: true},
		{name: "not git", command: "go test ./...", want: false},
		{name: "git substring in arg", command: "grep git README.md", want: false},
		{name: "git inside quoted string with separator", command: `echo "to deploy run && git push"`, want: false},
		{name: "git word inside quotes", command: `echo "use git to commit"`, want: false},
		{name: "empty", command: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, detectGitCommand(tt.command))
		})
	}
}

func TestDetectSafeGit(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    bool
	}{
		{name: "add", command: "git add -A", want: true},
		{name: "add paths", command: "git add internal/ main.go", want: true},
		{name: "add then commit is not safe", command: "git add -A && git commit -m x", want: false},
		{name: "status", command: "git status", want: true},
		{name: "check-ignore", command: "git check-ignore -v .tmp/foo", want: true},
		{name: "log", command: "git log --oneline -5", want: true},
		{name: "show", command: "git show HEAD --stat", want: true},
		{name: "show file at rev", command: "git show HEAD~1:main.go", want: true},
		{name: "rev-parse", command: "git rev-parse --verify refs/heads/main", want: true},
		{name: "symbolic-ref", command: "git symbolic-ref refs/remotes/origin/HEAD", want: true},
		{name: "remote get-url", command: "git remote get-url origin", want: true},
		{name: "remote show", command: "git remote -v", want: true},
		{name: "config read", command: "git config --get user.name", want: true},
		{name: "env prefix read-only", command: "GIT_PAGER=cat git log", want: true},
		{name: "chained read-only", command: "git status && git log", want: true},
		{name: "fetch is not read-only", command: "git fetch origin", want: false},
		{name: "pull is not read-only", command: "git pull", want: false},
		{name: "commit is not read-only", command: "git commit -m x", want: false},
		{name: "config write value", command: "git config user.name Bob", want: false},
		{name: "config unset", command: "git config --unset user.name", want: false},
		{name: "remote add", command: "git remote add origin url", want: false},
		{name: "remote set-url", command: "git remote set-url origin url", want: false},
		{name: "mixed read and write", command: "git status && git push", want: false},
		{name: "not git", command: "go test ./...", want: false},
		{name: "empty", command: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, detectSafeGit(tt.command))
		})
	}
}

func TestDetectNoVerify(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    bool
	}{
		{
			name:    "commit with no verify",
			command: "git commit --no-verify -m 'test'",
			want:    true,
		},
		{
			name:    "commit with no verify after message",
			command: "git commit -m 'test' --no-verify",
			want:    true,
		},
		{
			name:    "push with no verify",
			command: "git push --no-verify origin main",
			want:    true,
		},
		{
			name:    "git with global flag",
			command: "git -C /some/path commit --no-verify -m 'test'",
			want:    true,
		},
		{
			name:    "chained git command",
			command: "go test ./... && git commit --no-verify -m 'test'",
			want:    true,
		},
		{
			name:    "quoted mention in commit message",
			command: "git commit -m 'document --no-verify behavior'",
			want:    false,
		},
		{
			name:    "not git command",
			command: "go test --no-verify ./...",
			want:    false,
		},
		{
			name:    "empty command",
			command: "",
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, detectNoVerify(tt.command))
		})
	}
}

func TestDetectPolicyBlocked(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    bool
	}{
		{name: "create branch", command: "git branch feature", want: true},
		{name: "create branch from ref", command: "git branch feature main", want: true},
		{name: "branch copy", command: "git branch -c old new", want: true},
		{name: "branch rename", command: "git branch -m old new", want: true},
		{name: "list branches", command: "git branch", want: true},
		{name: "delete branch", command: "git branch -d feature", want: true},
		{name: "branch with global flag", command: "git -C /some/path branch feature", want: true},
		{name: "chained git branch", command: "go test ./... && git branch feature", want: true},
		{name: "checkout -b creates branch", command: "git checkout -b feature", want: true},
		{name: "checkout --orphan", command: "git checkout --orphan gh-pages", want: true},
		{name: "switch -c creates branch", command: "git switch -c feature", want: true},
		{name: "switch --create", command: "git switch --create feature", want: true},
		{name: "worktree add creates branch", command: "git worktree add ../wt feature", want: true},
		{name: "checkout existing branch", command: "git checkout main", want: true},
		{name: "checkout file", command: "git checkout -- file.go", want: true},
		{name: "restore file", command: "git restore file.go", want: true},
		{name: "restore staged", command: "git restore --staged file.go", want: true},
		{name: "reset hard", command: "git reset --hard", want: true},
		{name: "reset hard to ref", command: "git reset --hard HEAD~1", want: true},
		{name: "clean force", command: "git clean -fd", want: true},
		{name: "clean dry run", command: "git clean -n", want: true},
		{name: "switch existing branch", command: "git switch main", want: false},
		{name: "worktree list", command: "git worktree list", want: false},
		{name: "reset mixed unstages", command: "git reset HEAD file.go", want: false},
		{name: "reset soft", command: "git reset --soft HEAD~1", want: false},
		{name: "stash is allowed", command: "git stash", want: false},
		{name: "stash pop is allowed", command: "git stash pop", want: false},
		{name: "quoted mention", command: "git commit -m 'add branch docs'", want: false},
		{name: "not git command", command: "go branch ./...", want: false},
		{name: "empty command", command: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, detectPolicyBlocked(tt.command))
		})
	}
}

func TestDetectDeniedCommitType(t *testing.T) {
	tests := []struct {
		name      string
		command   string
		wantType  string
		wantFound bool
	}{
		{
			name:      "denied: style",
			command:   "git commit -m 'style: format code'",
			wantType:  "style",
			wantFound: true,
		},
		{
			name:      "denied: refactor",
			command:   "git commit -m 'refactor: extract method'",
			wantType:  "refactor",
			wantFound: true,
		},
		{
			name:      "denied: test",
			command:   "git commit -m 'test: add unit tests'",
			wantType:  "test",
			wantFound: true,
		},
		{
			name:      "denied: build",
			command:   "git commit -m 'build: update deps'",
			wantType:  "build",
			wantFound: true,
		},
		{
			name:      "denied: ci",
			command:   "git commit -m 'ci: fix pipeline'",
			wantType:  "ci",
			wantFound: true,
		},
		{
			name:      "denied: refactor with scope",
			command:   "git commit -m 'refactor(auth): simplify logic'",
			wantType:  "refactor",
			wantFound: true,
		},
		{
			name:      "denied: breaking change indicator",
			command:   "git commit -m 'feat!: rewrite API'",
			wantType:  "!",
			wantFound: true,
		},
		{
			name:      "denied: breaking change with scope",
			command:   "git commit -m 'fix(auth)!: change token format'",
			wantType:  "!",
			wantFound: true,
		},
		{
			name:      "allowed: feat",
			command:   "git commit -m 'feat: add feature'",
			wantFound: false,
		},
		{
			name:      "allowed: fix",
			command:   "git commit -m 'fix: resolve bug'",
			wantFound: false,
		},
		{
			name:      "allowed: perf",
			command:   "git commit -m 'perf: optimize query'",
			wantFound: false,
		},
		{
			name:      "allowed: deps",
			command:   "git commit -m 'deps: update modules'",
			wantFound: false,
		},
		{
			name:      "allowed: revert",
			command:   "git commit -m 'revert: undo change'",
			wantFound: false,
		},
		{
			name:      "allowed: docs",
			command:   "git commit -m 'docs: update readme'",
			wantFound: false,
		},
		{
			name:      "allowed: chore",
			command:   "git commit -m 'chore: cleanup'",
			wantFound: false,
		},
		{
			name:      "non-conventional commit",
			command:   "git commit -m 'random message'",
			wantFound: false,
		},
		{
			name:      "no commit message",
			command:   "git push origin main",
			wantFound: false,
		},
		{
			name:      "empty command",
			command:   "",
			wantFound: false,
		},
		{
			name:      "double quoted message",
			command:   `git commit -m "refactor: extract method"`,
			wantType:  "refactor",
			wantFound: true,
		},
		{
			name:      "heredoc commit message",
			command:   "git commit -m \"$(cat <<'EOF'\nstyle: format code\nEOF\n)\"",
			wantType:  "style",
			wantFound: true,
		},
		{
			name:      "heredoc commit message with body",
			command:   "git commit -m \"$(cat <<'EOF'\nrefactor: move routes\n\nMove setupRoutes for organization.\nEOF\n)\"",
			wantType:  "refactor",
			wantFound: true,
		},
		{
			name:      "heredoc allowed type",
			command:   "git commit -m \"$(cat <<'EOF'\nfeat: add endpoint\nEOF\n)\"",
			wantFound: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commitType, found := detectDeniedCommitType(tt.command)
			assert.Equal(t, tt.wantFound, found)

			if tt.wantFound {
				assert.Equal(t, tt.wantType, commitType)
			}
		})
	}
}
