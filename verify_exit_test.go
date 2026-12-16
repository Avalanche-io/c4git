package c4git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// c4git verify exits non-zero when a managed file's content is not in the
// working tree: a file left as its 90-byte C4 ID (not restored), a file
// that is gone, or one whose content is in no store (missing). It exits 0
// when every file is ok or only modified (an edit in the working tree, which
// git status reports). Measured on 1.0.27 (2b2f295): a fresh clone, whose
// files are all C4 IDs because filter.c4.* is repo-local config that a
// clone doesn't carry, verified as "Verified: 0 ok, 1 not restored", exit 0;
// a deleted file as "missing", exit 0.
func TestVerifyExitCode(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	repoDir, git, _ := testRepo(t)
	os.WriteFile(filepath.Join(repoDir, "hero.exr"), []byte("verify exit content"), 0644)
	git("add", ".gitattributes", ".gitignore", ".c4git.yaml", "hero.exr")
	git("commit", "-m", "initial commit")

	binName := "c4git"
	if runtime.GOOS == "windows" {
		binName = "c4git.exe"
	}
	bin := filepath.Join(t.TempDir(), binName)
	build := exec.Command("go", "build", "-o", bin, "./cmd/c4git")
	build.Dir = projectRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}
	home := t.TempDir()
	env := append(os.Environ(), "C4_STORE=", "HOME="+home, "USERPROFILE="+home)
	verify := func(dir string) (string, int) {
		t.Helper()
		cmd := exec.Command(bin, "verify")
		cmd.Dir = dir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if ee, ok := err.(*exec.ExitError); ok {
			return string(out), ee.ExitCode()
		} else if err != nil {
			t.Fatalf("c4git verify: %v", err)
		}
		return string(out), 0
	}

	if out, code := verify(repoDir); code != 0 || !strings.Contains(out, "ok") {
		t.Errorf("every file ok: exit %d, want 0:\n%s", code, out)
	}

	clone := filepath.Join(t.TempDir(), "clone")
	cl := exec.Command("git", "clone", "-q", repoDir, clone)
	cl.Env = env
	if out, err := cl.CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	if out, code := verify(clone); code == 0 || !strings.Contains(out, "not restored") {
		t.Errorf("fresh clone: exit %d, want non-zero, saying not restored:\n%s", code, out)
	}

	os.WriteFile(filepath.Join(repoDir, "hero.exr"), []byte("an edit"), 0644)
	if out, code := verify(repoDir); code != 0 || !strings.Contains(out, "modified") {
		t.Errorf("modified: exit %d, want 0:\n%s", code, out)
	}

	os.Remove(filepath.Join(repoDir, "hero.exr"))
	if out, code := verify(repoDir); code == 0 || !strings.Contains(out, "missing") {
		t.Errorf("deleted: exit %d, want non-zero, saying missing:\n%s", code, out)
	}
}
