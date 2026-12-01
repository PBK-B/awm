package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pbk-b/awm/internal/workspace"
)

func TestDissociateRemovesAlternates(t *testing.T) {
	fx := newFixture(t)
	base := filepath.Dir(fx.src)
	dst := filepath.Join(base, "dst")
	// 借用源仓库的对象进行 clone，产生 alternates 引用。
	runTestGit(t, base, "clone", "--reference", fx.src, testRemoteURL, dst)
	alt := filepath.Join(dst, ".git", "objects", "info", "alternates")
	if !workspace.Exists(alt) {
		t.Fatal("precondition: clone with --reference should create alternates")
	}

	if err := dissociate(dst); err != nil {
		t.Fatal(err)
	}
	if workspace.Exists(alt) {
		t.Fatal("alternates still present after dissociate")
	}
	// 删除源仓库后仓库仍应完整。
	if err := os.RemoveAll(fx.src); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dst, "fsck")
}
