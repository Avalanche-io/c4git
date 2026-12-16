package c4git_test

import (
	"io/ioutil"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A store object holding bytes that are not its C4 ID is never restored as
// if it were right: smudge exits non-zero naming both C4 IDs, git (with
// filter.c4.required, which c4git init sets) fails that file's checkout,
// and nothing reports the file as merely "modified". Measured on 1.0.27
// (2b2f295): the checkout exited 0 with the other bytes in the working
// tree, and c4git verify said "modified", exit 0.
func TestCheckoutRefusesAStoreObjectWithOtherBytes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	binDir := t.TempDir()
	binName := "c4git"
	if runtime.GOOS == "windows" {
		binName = "c4git.exe"
	}
	bin := filepath.Join(binDir, binName)
	build := exec.Command("go", "build", "-o", bin, "./cmd/c4git")
	build.Dir = projectRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}
	repoDir := t.TempDir()
	home := t.TempDir()
	env := append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"C4_STORE=", "HOME="+home, "USERPROFILE="+home)
	run := func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir = repoDir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(name string, args ...string) string {
		t.Helper()
		out, err := run(name, args...)
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
		}
		return out
	}
	must("git", "init", "-b", "main")
	must("git", "config", "user.email", "test@test.com")
	must("git", "config", "user.name", "Test")
	must(bin, "init")
	ioutil.WriteFile(filepath.Join(repoDir, "hero.exr"), []byte("the right frame bytes\n"), 0644)
	must("git", "add", ".gitattributes", ".gitignore", ".c4git.yaml", "hero.exr")
	must("git", "commit", "-m", "initial commit")
	id := strings.TrimSpace(must("git", "cat-file", "-p", "HEAD:hero.exr"))

	// The object's file in the repo's store, given other bytes.
	var obj string
	filepath.Walk(filepath.Join(repoDir, ".c4", "store"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == id {
			obj = p
		}
		return nil
	})
	if obj == "" {
		t.Fatalf("no object %s in the repo's store", id)
	}
	os.Chmod(obj, 0644)
	if err := ioutil.WriteFile(obj, []byte("some other bytes\n"), 0644); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(repoDir, "hero.exr"))

	// The checkout fails, naming the C4 ID.
	out, err := run("git", "checkout", "--", "hero.exr")
	if err == nil {
		t.Errorf("git checkout of a file whose store object holds other bytes exited 0:\n%s", out)
	}
	if !strings.Contains(out, id) {
		t.Errorf("the checkout's output does not name %s:\n%s", id, out)
	}
	if now, err := ioutil.ReadFile(filepath.Join(repoDir, "hero.exr")); err == nil && string(now) == "some other bytes\n" {
		t.Errorf("the other bytes were written to the working tree")
	}

	// verify does not call it merely "modified".
	vout, _ := run(bin, "verify")
	if strings.Contains(vout, "modified") {
		t.Errorf("verify reports the file as modified:\n%s", vout)
	}
}
