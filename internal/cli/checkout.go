package cli

import (
	"os"

	"github.com/pbk-b/awm/internal/gitutil"
	"github.com/pbk-b/awm/internal/workspace"
)

// checkoutDependency 让 dep.Path 存在，并检出主仓库记录的 submodule 提交。
// 目录已存在时直接 update，与原来 install 的行为一致。
// 目录缺失且锁文件中的本地来源可用时，先借用它的对象下载，失败则回退到上游。
// update 命令只在目录缺失时调用它（见 update.go）。
func checkoutDependency(dep workspace.Dependency, localSource string) error {
	if workspace.Exists(dep.Path) || !usableLocalSource(localSource) {
		return updateSubmodule(dep.Path)
	}
	// --reference 只是对象缓存：缺失的对象仍从 dep 的 URL 获取，所以本地仓库过旧也不会出错。
	if err := gitutil.Run("submodule", "update", "--init", "--recursive", "--reference", localSource, "--", dep.Path); err != nil {
		// 本地来源导致的失败（例如仓库损坏）：删除半成品，改为从上游拉取。
		cleanupFailedCheckout(dep.Path)
		return updateSubmodule(dep.Path)
	}
	return dissociate(dep.Path)
}

// updateSubmodule 初始化并检出指定 submodule。
func updateSubmodule(path string) error {
	return gitutil.Run("submodule", "update", "--init", "--recursive", "--", path)
}

// dissociate 把借来的对象复制进依赖自己的对象库，然后删除 alternates 引用。
// 与 git clone --dissociate 的做法相同：repack -a 会把 alternates 中的对象拷贝进本地包。
// 不这样做，依赖会一直指向本地源仓库，源仓库被删除或 gc 后 checkout 会损坏。
func dissociate(path string) error {
	if err := gitutil.Run("-C", path, "repack", "-a", "-d"); err != nil {
		return err
	}
	alt, err := gitutil.Output("-C", path, "rev-parse", "--path-format=absolute", "--git-path", "objects/info/alternates")
	if err != nil {
		return err
	}
	if err := os.Remove(alt); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// cleanupFailedCheckout 删除失败的 checkout 目录及其 .git/modules 数据，便于重新拉取。
// 只在目录原本不存在时调用（由 checkoutDependency 保证），所以不会删除用户已有的文件。
func cleanupFailedCheckout(path string) {
	_ = os.RemoveAll(path)
	if dir, err := submoduleGitDir(path); err == nil {
		_ = os.RemoveAll(dir)
	}
}

// submoduleGitDir 返回 path 对应的 .git/modules/<path> 绝对路径，即 submodule 的 Git 数据目录。
// --path-format=absolute 需要 Git 2.31 及以上。
func submoduleGitDir(path string) (string, error) {
	return gitutil.Output("rev-parse", "--path-format=absolute", "--git-path", "modules/"+path)
}
