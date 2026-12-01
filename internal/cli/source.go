package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pbk-b/awm/internal/gitutil"
	"github.com/pbk-b/awm/internal/workspace"
)

// isPathArg 只看字符串形式，不访问磁盘。
// 绝对路径、"."、".."、以 "./" 或 "../" 开头的写法都视为路径。
func isPathArg(s string) bool {
	return filepath.IsAbs(s) || s == "." || s == ".." ||
		strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../")
}

// isLocalSource 判断 awm add 的参数是否指向本地仓库。
// 写法是路径，或者磁盘上已存在该目录，都按本地处理。
// 其余（如 git@host:org/repo.git、https://...）按远程 URL 处理。
func isLocalSource(arg string) bool {
	if isPathArg(arg) {
		return true
	}
	info, err := os.Stat(arg)
	return err == nil && info.IsDir()
}

// sameDir 判断两个路径是否指向同一个目录。
// macOS 的临时目录带符号链接（/var -> /private/var），而 git 输出的是解析后的真实路径，
// 所以比较前两边都要 EvalSymlinks，否则会误判为不同目录。
func sameDir(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// resolveLocalRepo 校验本地仓库，返回它的绝对路径和共享用的远程地址（origin）。
func resolveLocalRepo(arg string) (dir, remote string, err error) {
	// 相对路径以当前工作目录为基准。awm 的其他命令也假定在工作区根目录执行。
	dir, err = filepath.Abs(arg)
	if err != nil {
		return "", "", err
	}

	// 必须是仓库根目录。子目录作为 clone 源会得到错误内容。
	top, err := gitutil.Output("-C", dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", fmt.Errorf("%s is not a git repository", dir)
	}
	if !sameDir(top, dir) {
		return "", "", fmt.Errorf("%s is not the root of its repository (root: %s)", dir, top)
	}

	// 不能把工作区自己添加为依赖。
	wd, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	if sameDir(dir, wd) {
		return "", "", fmt.Errorf("cannot add the workspace itself as a dependency")
	}

	// 共享声明需要远程地址，所以源仓库必须配置 origin。
	// 用 git config 读取原始值：remote get-url 会展开 insteadOf 重写，得到的可能是本机路径。
	remote, err = gitutil.Output("-C", dir, "config", "--get", "remote.origin.url")
	if err != nil {
		return "", "", fmt.Errorf("%s has no origin remote; configure one so the dependency can be shared", dir)
	}
	// origin 本身是本地路径时，得不到其他机器可用的地址。
	if isPathArg(remote) || strings.HasPrefix(remote, "file://") {
		return "", "", fmt.Errorf("origin of %s is a local path (%s); set a shareable remote URL first", dir, remote)
	}
	return dir, remote, nil
}

// usableLocalSource 判断锁文件中记录的本地路径能否作为对象缓存。
// 路径不存在（例如换了机器）或不是仓库根目录时返回 false，调用方回退到上游。
func usableLocalSource(path string) bool {
	if !workspace.Exists(path) {
		return false
	}
	top, err := gitutil.Output("-C", path, "rev-parse", "--show-toplevel")
	return err == nil && sameDir(top, path)
}
