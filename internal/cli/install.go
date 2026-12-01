package cli

import (
	"fmt"

	"github.com/pbk-b/awm/internal/workspace"
)

func cmdInstall(args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: awm install")
	}
	m, err := workspace.ReadMetadata()
	if err != nil {
		return err
	}
	// local_source_path 只存在于锁文件中，重建锁之前必须先读出来，否则会丢失。
	// 锁文件不存在时得到零值，之后按“没有本地来源”处理。
	old, _ := workspace.ReadLock()
	if err := ensureGitExclude(); err != nil {
		return err
	}
	if len(m.Dependencies) == 0 {
		return workspace.WriteLock(workspace.DefaultLock(m.Name))
	}
	l := workspace.DefaultLock(m.Name)
	for _, name := range workspace.SortedDepNames(m.Dependencies) {
		dep := m.Dependencies[name]
		localSource := old.Dependencies[name].LocalSourcePath
		if err := checkoutDependency(dep, localSource); err != nil {
			return err
		}
		l.Dependencies[name] = workspace.NewLockEntry(dep, localSource)
	}
	if err := workspace.WriteLock(l); err != nil {
		return err
	}
	fmt.Println("Dependencies installed.")
	return nil
}
