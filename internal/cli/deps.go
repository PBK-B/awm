package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pbk-b/awm/internal/gitutil"
	"github.com/pbk-b/awm/internal/workspace"
)

func cmdAdd(args []string) error {
	return addWithFetch(args, gitutil.RunCLocale)
}

func addWithFetch(args []string, fetch func(...string) error) error {
	var gitPassthrough []string
	for i, a := range args {
		if a == "--" {
			gitPassthrough = args[i+1:]
			args = args[:i]
			break
		}
	}
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	role := fs.String("role", "", "dependency role")
	branch := fs.String("branch", "", "dependency branch")
	purpose := fs.String("purpose", "", "dependency purpose")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: awm add <url|path> [name]")
	}

	url := fs.Arg(0)
	// localDir 非空表示从本地仓库添加：clone 源用它的绝对路径，
	// url 替换为 origin 的远程地址，之后写入 .gitmodules 和 .awm-metadata.json。
	var localDir string
	if isLocalSource(url) {
		dir, remote, err := resolveLocalRepo(url)
		if err != nil {
			return err
		}
		localDir, url = dir, remote
	}

	name := workspace.InferRepoName(url)
	if fs.NArg() > 1 {
		name = fs.Arg(1)
	}
	if name == "" {
		return fmt.Errorf("could not infer dependency name")
	}
	if !workspace.Exists(workspace.MetadataPath) {
		return fmt.Errorf("%s not found; run awm init first", workspace.MetadataPath)
	}
	path := filepath.ToSlash(filepath.Join(workspace.WorkspaceDir, name))
	if workspace.Exists(path) {
		return fmt.Errorf("dependency path already exists: %s", path)
	}
	if localDir != "" && gitutil.Dirty(localDir) {
		// 只使用已提交的 HEAD，未提交的修改不会进入依赖。
		fmt.Fprintf(os.Stderr, "warning: %s has uncommitted changes; only its committed HEAD is added\n", localDir)
	}

	gitArgs := []string{"submodule", "add", "-f"}
	if localDir != "" {
		// Git 2.38.1 起 submodule 默认禁止 file 协议（CVE-2022-39253 修复）。
		// 只对这一次本地 clone 放开，源仓库由用户明确指定。-c 必须位于子命令之前。
		gitArgs = append([]string{"-c", "protocol.file.allow=always"}, gitArgs...)
	}
	if *branch != "" {
		gitArgs = append(gitArgs, "-b", *branch)
	}
	gitArgs = append(gitArgs, gitPassthrough...)
	// clone 源：本地仓库用绝对路径，远程仓库用 URL。
	cloneSource := url
	var previous submoduleAddState
	if localDir != "" {
		cloneSource = localDir
		previous = captureSubmoduleAddState(path, gitPassthrough)
	}
	gitArgs = append(gitArgs, cloneSource, path)
	if err := gitutil.RunPassthrough("add", gitArgs...); err != nil {
		return err
	}
	if localDir != "" {
		// Remember what Git wrote before fetch, so rollback can preserve intervening edits.
		setupErr := setLocalAddURL(path, url)
		added := captureAddedSubmodule(path)
		if setupErr == nil {
			setupErr = finishLocalAdd(path, url, fetch)
		}
		if setupErr != nil {
			if err := rollbackSubmoduleAdd(path, previous, added); err != nil {
				return errors.Join(setupErr, fmt.Errorf("awm add: rollback incomplete: %w", err))
			}
			return setupErr
		}
	}

	m, err := workspace.ReadMetadata()
	if err != nil {
		return err
	}
	m.Dependencies[name] = workspace.Dependency{URL: url, Path: path, Role: *role, Manager: workspace.Manager, Branch: *branch, Purpose: *purpose}
	if err := workspace.WriteMetadata(m); err != nil {
		return err
	}
	// 本地路径只写入锁文件。它在其他机器上可能不存在，install 会回退到 URL。
	if err := workspace.RefreshLockEntry(name, m.Dependencies[name], localDir); err != nil {
		return err
	}
	fmt.Printf("Added %s at %s\n", name, path)
	return nil
}

func setLocalAddURL(path, remote string) error {
	// set-url 同时更新 .gitmodules 和 submodule 自身的 origin，两者都指向远程。
	if err := gitutil.Run("submodule", "set-url", "--", path, remote); err != nil {
		return err
	}
	// .gitmodules 是共享文件，需要与 gitlink 一起暂存。
	return gitutil.Run("add", ".gitmodules")
}

// finishLocalAdd verifies the checked-out commit against the refreshed remote branches.
func finishLocalAdd(path, remote string, fetch func(...string) error) error {
	// 从远程获取引用。--prune 删除 clone 时从本地仓库复制来的旧 origin/* 引用，
	// 否则未推送的本地提交会被误判为已在远程。
	if err := fetchWithRefRetry(func() error {
		return fetch("-C", path, "fetch", "--prune", "origin")
	}); err != nil {
		return fmt.Errorf("cannot fetch %s: %w", remote, err)
	}
	commit := gitutil.Commit(path)
	// 查找远程跟踪分支中，哪些分支的历史包含当前提交。没有结果说明提交只存在于本地。
	out, err := gitutil.Output("-C", path, "for-each-ref", "--contains", commit, "--count=1", "--format=%(refname)", "refs/remotes/origin")
	if err != nil {
		return err
	}
	if out == "" {
		return fmt.Errorf("commit %s is not on %s; push it before adding", workspace.Short(commit), remote)
	}
	return nil
}

func fetchWithRefRetry(fetch func() error) error {
	err := fetch()
	if err == nil || !isFetchRefConflict(err) {
		return err
	}
	if retryErr := fetch(); retryErr != nil {
		return errors.Join(err, fmt.Errorf("fetch retry failed: %w", retryErr))
	}
	return nil
}

func isFetchRefConflict(err error) bool {
	conflict := false
	for _, line := range strings.Split(err.Error(), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "error: fetching ref refs/remotes/origin/") &&
			strings.HasSuffix(line, " failed: incorrect old value provided") {
			conflict = true
		} else if strings.HasPrefix(line, "error:") || strings.HasPrefix(line, "fatal:") ||
			strings.HasPrefix(line, "remote: error:") || strings.HasPrefix(line, "remote: fatal:") ||
			strings.HasPrefix(line, "! ") {
			return false
		}
	}
	return conflict
}

func cmdRemove(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: awm remove <name>")
	}
	name := args[0]
	m, err := workspace.ReadMetadata()
	if err != nil {
		return err
	}
	dep, ok := m.Dependencies[name]
	if !ok {
		return fmt.Errorf("dependency not found: %s", name)
	}
	_ = gitutil.Run("submodule", "deinit", "-f", dep.Path)
	if workspace.Exists(dep.Path) {
		if err := gitutil.Run("rm", "-f", dep.Path); err != nil {
			return err
		}
	}
	delete(m.Dependencies, name)
	if err := workspace.WriteMetadata(m); err != nil {
		return err
	}
	if l, err := workspace.ReadLock(); err == nil {
		delete(l.Dependencies, name)
		if err := workspace.WriteLock(l); err != nil {
			return err
		}
	}
	fmt.Printf("Removed %s\n", name)
	return nil
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	role := fs.String("role", "", "filter by role")
	asJSON := fs.Bool("json", false, "print json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m, err := workspace.ReadMetadata()
	if err != nil {
		return err
	}
	l, _ := workspace.ReadLock()
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(m.Dependencies)
	}
	fmt.Printf("%-20s %-12s %-10s %-12s %-10s\n", "Name", "Role", "Status", "Branch", "Commit")
	for _, name := range workspace.SortedDepNames(m.Dependencies) {
		dep := m.Dependencies[name]
		if *role != "" && dep.Role != *role {
			continue
		}
		lock := l.Dependencies[name]
		status, commit, branch := "missing", "-", dep.Branch
		if lock.Installed && workspace.Exists(dep.Path) {
			status = "ok"
			commit = workspace.Short(lock.Commit)
			if branch == "" {
				branch = lock.ResolvedBranch
			}
		}
		fmt.Printf("%-20s %-12s %-10s %-12s %-10s\n", name, dep.Role, status, branch, commit)
	}
	return nil
}
