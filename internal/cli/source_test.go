package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// newSourceRepo 创建一个仓库，origin 非空时配置为 origin。
func newSourceRepo(t *testing.T, dir, origin string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "init")
	if origin != "" {
		runTestGit(t, dir, "remote", "add", "origin", origin)
	}
}

func TestIsLocalSource(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]bool{
		"../xxx":                         true,
		"./xxx":                          true,
		filepath.Join(dir, "missing"):    true,
		dir:                              true,
		"git@github.com:org/xxx.git":     false,
		"https://github.com/org/xxx.git": false,
		"org/xxx-not-exist":              false,
	}
	for in, want := range cases {
		if got := isLocalSource(in); got != want {
			t.Fatalf("isLocalSource(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestResolveLocalRepo(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	newSourceRepo(t, ws, "")
	inTestDir(t, ws)

	t.Run("no origin", func(t *testing.T) {
		repo := filepath.Join(base, "no-origin")
		newSourceRepo(t, repo, "")
		if _, _, err := resolveLocalRepo(repo); err == nil {
			t.Fatal("expected error without origin")
		}
	})

	t.Run("origin is local path", func(t *testing.T) {
		repo := filepath.Join(base, "local-origin")
		newSourceRepo(t, repo, filepath.Join(base, "local-upstream"))
		if _, _, err := resolveLocalRepo(repo); err == nil {
			t.Fatal("expected error when origin is a local path")
		}
	})

	t.Run("subdirectory", func(t *testing.T) {
		repo := filepath.Join(base, "with-sub")
		newSourceRepo(t, repo, "git@example.com:org/sub.git")
		sub := filepath.Join(repo, "sub")
		if err := os.Mkdir(sub, 0755); err != nil {
			t.Fatal(err)
		}
		if _, _, err := resolveLocalRepo(sub); err == nil {
			t.Fatal("expected error for a subdirectory of a repository")
		}
	})

	t.Run("not a repository", func(t *testing.T) {
		plain := filepath.Join(base, "plain")
		if err := os.Mkdir(plain, 0755); err != nil {
			t.Fatal(err)
		}
		if _, _, err := resolveLocalRepo(plain); err == nil {
			t.Fatal("expected error for a plain directory")
		}
	})

	t.Run("workspace itself", func(t *testing.T) {
		if _, _, err := resolveLocalRepo("."); err == nil {
			t.Fatal("expected error when adding the workspace itself")
		}
	})

	t.Run("valid", func(t *testing.T) {
		repo := filepath.Join(base, "valid")
		newSourceRepo(t, repo, "git@example.com:org/valid.git")
		dir, remote, err := resolveLocalRepo(repo)
		if err != nil {
			t.Fatal(err)
		}
		if !sameDir(dir, repo) {
			t.Fatalf("dir = %q, want %q", dir, repo)
		}
		if remote != "git@example.com:org/valid.git" {
			t.Fatalf("remote = %q", remote)
		}
	})
}
