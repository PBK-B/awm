package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pbk-b/awm/internal/gitutil"
	"github.com/pbk-b/awm/internal/workspace"
)

const (
	// testRemoteURL 是依赖应当记录的远程地址。测试中它通过 insteadOf 指向本地裸仓库。
	testRemoteURL = "git@example.com:org/xxx.git"
	testDepPath   = ".agents/workspace/xxx"
)

// setupInsteadOf 在临时 GIT_CONFIG_GLOBAL 中把 git@example.com:org/ 重写为本地目录。
// 依赖记录的是 SSH 形式的 URL，而 fetch 实际走本地，测试不需要网络。
// protocol.file.allow=always 允许 submodule 从本地路径拉取，只在测试环境中开启。
func setupInsteadOf(t *testing.T, remoteRoot string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	// Use slash separators for the URL prefix and let Git quote the config key.
	runTestGit(t, remoteRoot, "config", "--file", cfg, "url."+filepath.ToSlash(remoteRoot)+"/.insteadOf", "git@example.com:org/")
	runTestGit(t, remoteRoot, "config", "--file", cfg, "protocol.file.allow", "always")
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
}

// fixture 是本地测试环境：
// base/remote/xxx.git 是上游裸仓库，base/xxx 是已推送的源仓库，base/ws 是工作区。
type fixture struct {
	src string
	ws  string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	base := t.TempDir()
	remoteRoot := filepath.Join(base, "remote")
	if err := os.Mkdir(remoteRoot, 0755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, base, "init", "--bare", filepath.Join(remoteRoot, "xxx.git"))
	setupInsteadOf(t, remoteRoot)

	fx := fixture{src: filepath.Join(base, "xxx"), ws: filepath.Join(base, "ws")}
	newSourceRepo(t, fx.src, testRemoteURL)
	commitTestFile(t, fx.src, "a.txt", "one")
	runTestGit(t, fx.src, "push", "origin", "HEAD")

	newSourceRepo(t, fx.ws, "")
	commitTestFile(t, fx.ws, "README.md", "workspace")
	inTestDir(t, fx.ws)
	if err := workspace.WriteMetadata(workspace.DefaultMetadata("ws")); err != nil {
		t.Fatal(err)
	}
	return fx
}

func commitTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", name)
	runTestGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", name)
}

// simulateFreshClone 模拟在另一台机器上执行 install 前的状态：
// 删除依赖的工作目录和 .git/modules 数据，但保留主仓库中的 gitlink 与 .gitmodules。
func simulateFreshClone(t *testing.T, path string) {
	t.Helper()
	runTestGit(t, ".", "submodule", "deinit", "-f", "--", path)
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	dir, err := submoduleGitDir(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
}

func TestAddLocalRelativePathRecordsRemoteURL(t *testing.T) {
	fx := newFixture(t)
	if err := cmdAdd([]string{"../xxx"}); err != nil {
		t.Fatal(err)
	}

	// .gitmodules 是共享声明，必须是远程地址，不能包含本机路径。
	gitmodules := testReadFile(t, ".gitmodules")
	if !strings.Contains(gitmodules, testRemoteURL) {
		t.Fatalf(".gitmodules does not contain remote URL:\n%s", gitmodules)
	}
	if strings.Contains(gitmodules, fx.src) {
		t.Fatalf(".gitmodules contains local path:\n%s", gitmodules)
	}

	// checkout 的 origin 也应是远程地址，之后的 pull 才能工作。
	if got := runTestGit(t, testDepPath, "config", "--get", "remote.origin.url"); got != testRemoteURL {
		t.Fatalf("origin = %q, want %q", got, testRemoteURL)
	}
	// 检出的提交应与源仓库 HEAD 一致。
	if got, want := runTestGit(t, testDepPath, "rev-parse", "HEAD"), runTestGit(t, fx.src, "rev-parse", "HEAD"); got != want {
		t.Fatalf("checkout HEAD = %s, want %s", got, want)
	}

	m, err := workspace.ReadMetadata()
	if err != nil {
		t.Fatal(err)
	}
	if dep := m.Dependencies["xxx"]; dep.URL != testRemoteURL || dep.Path != testDepPath {
		t.Fatalf("metadata dependency = %#v", dep)
	}

	l, err := workspace.ReadLock()
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Dependencies["xxx"].LocalSourcePath; !sameDir(got, fx.src) {
		t.Fatalf("lock local_source_path = %q, want %q", got, fx.src)
	}
}

func TestAddLocalRejectsUnpushedCommit(t *testing.T) {
	fx := newFixture(t)
	commitTestFile(t, fx.src, "b.txt", "unpushed")

	err := cmdAdd([]string{"../xxx"})
	if err == nil || !strings.Contains(err.Error(), "push it before adding") {
		t.Fatalf("cmdAdd error = %v, want unpushed-commit error", err)
	}

	// 失败后不能留下任何残留：目录、gitlink、.gitmodules 条目、.git/modules 数据、声明与锁文件。
	if workspace.Exists(testDepPath) {
		t.Fatal("dependency directory left behind")
	}
	if workspace.Exists(".gitmodules") && strings.Contains(testReadFile(t, ".gitmodules"), "xxx") {
		t.Fatal(".gitmodules still declares the dependency")
	}
	if strings.Contains(runTestGit(t, ".", "ls-files"), testDepPath) {
		t.Fatal("gitlink left in index")
	}
	dir, err := submoduleGitDir(testDepPath)
	if err != nil {
		t.Fatal(err)
	}
	if workspace.Exists(dir) {
		t.Fatal(".git/modules data left behind")
	}
	m, err := workspace.ReadMetadata()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Dependencies) != 0 {
		t.Fatalf("metadata changed: %#v", m.Dependencies)
	}
	if workspace.Exists(workspace.LockPath) {
		t.Fatal("lock file written on failure")
	}
}

func TestAddLocalRejectsMissingOrigin(t *testing.T) {
	fx := newFixture(t)
	runTestGit(t, fx.src, "remote", "remove", "origin")

	if err := cmdAdd([]string{"../xxx"}); err == nil {
		t.Fatal("expected error without origin")
	}
	if workspace.Exists(testDepPath) {
		t.Fatal("dependency directory created despite error")
	}
}

const fetchRefConflict = "error: fetching ref refs/remotes/origin/main failed: incorrect old value provided"

func TestAddLocalRetriesFetchRefConflict(t *testing.T) {
	newFixture(t)
	calls := 0
	err := addWithFetch([]string{"../xxx"}, func(args ...string) error {
		calls++
		if calls == 1 {
			return errors.New(fetchRefConflict)
		}
		return gitutil.Run(args...)
	})
	if err != nil || calls != 2 {
		t.Fatalf("add error = %v, fetch calls = %d, want success after two fetches", err, calls)
	}
	m, err := workspace.ReadMetadata()
	if err != nil || m.Dependencies["xxx"].Path != testDepPath {
		t.Fatalf("metadata = %#v, error = %v", m, err)
	}
	l, err := workspace.ReadLock()
	commit := runTestGit(t, testDepPath, "rev-parse", "HEAD")
	if err != nil || l.Dependencies["xxx"].Commit != commit {
		t.Fatalf("lock = %#v, error = %v, want commit %s", l, err, commit)
	}
	if index := runTestGit(t, ".", "ls-files", "--stage", "--", testDepPath); !strings.HasPrefix(index, "160000 "+commit+" 0\t") {
		t.Fatalf("gitlink = %q, want commit %s", index, commit)
	}
}

func TestAddLocalFetchFailureRollsBackWithoutGitlink(t *testing.T) {
	newFixture(t)
	runTestGit(t, ".", "config", "--file", ".gitmodules", "submodule.other.path", ".agents/workspace/other")
	runTestGit(t, ".", "config", "--file", ".gitmodules", "submodule.other.url", testRemoteURL)
	runTestGit(t, ".", "add", ".gitmodules")
	beforeFile := testReadFile(t, ".gitmodules")
	beforeIndex := runTestGit(t, ".", "ls-files", "--stage", "--", ".gitmodules")
	args := []string{"../xxx", "--", "--name", "custom/Folio"}
	calls := 0
	err := addWithFetch(args, func(...string) error {
		calls++
		if calls == 1 {
			runTestGit(t, ".", "update-index", "--force-remove", "--", testDepPath)
		}
		return errors.New(fetchRefConflict)
	})
	if err == nil || calls != 2 || !strings.Contains(err.Error(), "fetch retry failed") || strings.Contains(err.Error(), "rollback incomplete") {
		t.Fatalf("add error = %v, fetch calls = %d, want two fetch failures and a complete rollback", err, calls)
	}
	if got := testReadFile(t, ".gitmodules"); got != beforeFile {
		t.Fatalf("working .gitmodules = %q, want %q", got, beforeFile)
	}
	if got := runTestGit(t, ".", "ls-files", "--stage", "--", ".gitmodules"); got != beforeIndex {
		t.Fatalf("staged .gitmodules = %q, want %q", got, beforeIndex)
	}
	gitDir, err := submoduleGitDir("custom/Folio")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{testDepPath, gitDir, workspace.LockPath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s was not removed: %v", path, err)
		}
	}
	config, err := readSubmoduleConfig()
	if err != nil || len(config) != 0 {
		t.Fatalf("local submodule configuration = %#v, error = %v", config, err)
	}
	if err := cmdAdd(args); err != nil {
		t.Fatalf("rerun after rollback: %v", err)
	}
}

func TestAddLocalRollbackReportsChangedWorktree(t *testing.T) {
	newFixture(t)
	localFile := filepath.Join(testDepPath, "keep.txt")
	failed := errors.New("fatal: authentication failed")
	calls := 0
	err := addWithFetch([]string{"../xxx"}, func(...string) error {
		calls++
		if err := os.WriteFile(localFile, []byte("local work"), 0644); err != nil {
			t.Fatal(err)
		}
		return failed
	})
	if calls != 1 || !errors.Is(err, failed) || !strings.Contains(err.Error(), "rollback incomplete") || !strings.Contains(err.Error(), testDepPath) {
		t.Fatalf("add error = %v, fetch calls = %d, want original error and rollback details", err, calls)
	}
	if got := testReadFile(t, localFile); got != "local work" {
		t.Fatalf("worktree file = %q", got)
	}
	if got := runTestGit(t, ".", "ls-files", "--stage", "--", ".gitmodules", testDepPath); got != "" {
		t.Fatalf("rollback left index entries: %s", got)
	}
}

func TestAddLocalRollbackPreservesReusedGitDir(t *testing.T) {
	newFixture(t)
	if err := cmdAdd([]string{"../xxx"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdRemove([]string{"xxx"}); err != nil {
		t.Fatal(err)
	}
	gitDir, err := submoduleGitDir(testDepPath)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	failed := errors.New("fatal: authentication failed")
	err = addWithFetch([]string{"../xxx"}, func(...string) error { return failed })
	if !errors.Is(err, failed) || strings.Contains(err.Error(), "rollback incomplete") {
		t.Fatalf("add error = %v, want fetch failure and complete rollback", err)
	}
	if after, err := os.Stat(gitDir); err != nil || !os.SameFile(before, after) {
		t.Fatalf("original module Git directory was not preserved: %v", err)
	}
	if err := cmdAdd([]string{"../xxx"}); err != nil {
		t.Fatalf("rerun with reused Git directory: %v", err)
	}
}

func TestInstallUsesLocalSourceAndDissociates(t *testing.T) {
	fx := newFixture(t)
	if err := cmdAdd([]string{"../xxx"}); err != nil {
		t.Fatal(err)
	}
	commit := runTestGit(t, fx.src, "rev-parse", "HEAD")

	simulateFreshClone(t, testDepPath)
	if err := cmdInstall(nil); err != nil {
		t.Fatal(err)
	}
	if got := runTestGit(t, testDepPath, "rev-parse", "HEAD"); got != commit {
		t.Fatalf("installed HEAD = %s, want %s", got, commit)
	}

	// 安装后不能再依赖本地源仓库的对象。
	dir, err := submoduleGitDir(testDepPath)
	if err != nil {
		t.Fatal(err)
	}
	if workspace.Exists(filepath.Join(dir, "objects", "info", "alternates")) {
		t.Fatal("alternates still reference the local source")
	}

	// 删除源仓库后，依赖仍应完整可用。
	if err := os.RemoveAll(fx.src); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, testDepPath, "fsck")
}

func TestInstallFallsBackToUpstreamWhenLocalSourceMissing(t *testing.T) {
	fx := newFixture(t)
	if err := cmdAdd([]string{"../xxx"}); err != nil {
		t.Fatal(err)
	}
	commit := runTestGit(t, fx.src, "rev-parse", "HEAD")
	l, err := workspace.ReadLock()
	if err != nil {
		t.Fatal(err)
	}
	recorded := l.Dependencies["xxx"].LocalSourcePath

	if err := os.RemoveAll(fx.src); err != nil {
		t.Fatal(err)
	}
	simulateFreshClone(t, testDepPath)
	if err := cmdInstall(nil); err != nil {
		t.Fatal(err)
	}
	if got := runTestGit(t, testDepPath, "rev-parse", "HEAD"); got != commit {
		t.Fatalf("installed HEAD = %s, want %s", got, commit)
	}

	// 本地路径在当前机器上不存在时，锁文件中的记录应当保留，不能被清空。
	l, err = workspace.ReadLock()
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Dependencies["xxx"].LocalSourcePath; got != recorded {
		t.Fatalf("local_source_path = %q, want %q", got, recorded)
	}
}

func TestUpdateKeepsCheckoutAndLocalSource(t *testing.T) {
	newFixture(t)
	if err := cmdAdd([]string{"../xxx"}); err != nil {
		t.Fatal(err)
	}
	before, err := workspace.ReadLock()
	if err != nil {
		t.Fatal(err)
	}

	if err := cmdUpdate([]string{"xxx"}); err != nil {
		t.Fatal(err)
	}
	after, err := workspace.ReadLock()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := after.Dependencies["xxx"].LocalSourcePath, before.Dependencies["xxx"].LocalSourcePath; got != want {
		t.Fatalf("local_source_path = %q, want %q", got, want)
	}
	if got := runTestGit(t, testDepPath, "rev-parse", "HEAD"); got != before.Dependencies["xxx"].Commit {
		t.Fatalf("update changed checkout HEAD to %s", got)
	}
}
