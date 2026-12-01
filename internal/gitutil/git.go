package gitutil

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/pbk-b/awm/internal/output"
)

func IsRepo() bool { return exec.Command("git", "rev-parse", "--is-inside-work-tree").Run() == nil }

func Run(args ...string) error {
	return run(exec.Command("git", args...))
}

// RunCLocale runs Git with stable diagnostic text for callers that classify errors.
func RunCLocale(args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	return run(cmd)
}

func run(cmd *exec.Cmd) error {
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s failed: %w\n%s", strings.Join(cmd.Args[1:], " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func RunPassthrough(operation string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return output.PassthroughFailure(output.Source{Operation: operation, Kind: "upstream", Name: "git", Command: "git", Args: args}, err)
	}
	return nil
}

// Output 返回 git 的标准输出（去掉首尾空白）。stderr 不混入结果，只在失败时放进错误信息。
func Output(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s failed: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func Commit(path string) string {
	out, err := Output("-C", path, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

func Branch(path string) string {
	out, err := Output("-C", path, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

func Dirty(path string) bool {
	out, err := Output("-C", path, "status", "--porcelain")
	return err == nil && out != ""
}
