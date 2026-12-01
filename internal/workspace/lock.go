package workspace

import "github.com/pbk-b/awm/internal/gitutil"

// NewLockEntry 根据依赖声明和当前 checkout 状态生成锁文件条目。
// localSource 为空表示没有本地来源。
func NewLockEntry(dep Dependency, localSource string) LockEntry {
	return LockEntry{
		URL:             dep.URL,
		Path:            dep.Path,
		Manager:         dep.Manager,
		Role:            dep.Role,
		RequestedBranch: dep.Branch,
		ResolvedBranch:  gitutil.Branch(dep.Path),
		Commit:          gitutil.Commit(dep.Path),
		Remote:          "origin",
		Dirty:           gitutil.Dirty(dep.Path),
		Installed:       Exists(dep.Path),
		LastCheckedAt:   Now(),
		LocalSourcePath: localSource,
	}
}

// RefreshLockEntry 刷新单个依赖的锁文件条目。
// localSource 为空时保留锁文件中已有的值，这样 update 不会丢失本地来源。
func RefreshLockEntry(name string, dep Dependency, localSource string) error {
	l, err := ReadLock()
	if err != nil {
		if Missing(err) {
			root := "workspace"
			if m, merr := ReadMetadata(); merr == nil {
				root = m.Name
			}
			l = DefaultLock(root)
		} else {
			return err
		}
	}
	// 条目不存在时读到零值，LocalSourcePath 为空字符串。
	if localSource == "" {
		localSource = l.Dependencies[name].LocalSourcePath
	}
	l.Dependencies[name] = NewLockEntry(dep, localSource)
	return WriteLock(l)
}
