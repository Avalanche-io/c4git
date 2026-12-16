package c4git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Avalanche-io/c4"
	c4store "github.com/Avalanche-io/c4/store"
)

// A local content store that is configured (C4_STORE, or the first store
// line in ~/.c4/config) and can't be opened stops every c4git command that
// uses a store, naming it, before anything is stored: none falls back to
// the repo-local .c4/store, which a clone elsewhere expecting the named
// store would not have. With no store configured, or a first entry that is
// not a local path (an S3 URI, which c4git doesn't use), the repo-local
// store is used, as the README says. Measured on 1.0.27 (2b2f295): C4_STORE
// naming a regular file, and a path under a folder that can't be read, each
// stored the object in .c4/store, exit 0, and status and verify said
// "using repo-local store".

// storeEnv builds c4git and a fresh initialised repo, and returns the
// binary, the repo, and the environment each case adjusts.
func storeEnv(t *testing.T) (bin, repo, home string, env []string) {
	t.Helper()
	binDir := t.TempDir()
	name := "c4git"
	if runtime.GOOS == "windows" {
		name = "c4git.exe"
	}
	bin = filepath.Join(binDir, name)
	build := exec.Command("go", "build", "-o", bin, "./cmd/c4git")
	build.Dir = projectRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}
	repo = t.TempDir()
	home = t.TempDir()
	sep := ":"
	if runtime.GOOS == "windows" {
		sep = ";"
	}
	for _, kv := range os.Environ() {
		k := kv[:strings.IndexByte(kv, '=')+1]
		switch strings.ToUpper(k) {
		case "PATH=", "HOME=", "USERPROFILE=", "XDG_CONFIG_HOME=", "C4_STORE=", "AWS_ACCESS_KEY_ID=", "AWS_SECRET_ACCESS_KEY=":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "PATH="+binDir+sep+os.Getenv("PATH"), "HOME="+home, "USERPROFILE="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+filepath.Join(home, ".gitconfig"))
	for _, args := range [][]string{
		{"git", "init", "-q", "-b", "main"},
		{"git", "config", "user.email", "test@test.com"},
		{"git", "config", "user.name", "Test"},
		{bin, "init"},
	} {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = repo
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return bin, repo, home, env
}

// run runs name with args in dir, stdin from input, and returns its
// combined output and exit code.
func run(t *testing.T, dir string, env []string, input string, name string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	} else if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	return string(out), 0
}

func objects(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			n++
		}
		return nil
	})
	return n
}

var pointer = c4.Identify(strings.NewReader("picture bytes\n")).String()

func TestConfiguredStoreThatCannotBeOpenedRefuses(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, home string) (envAdd []string, names string)
	}{
		{"C4_STORE names a regular file", func(t *testing.T, home string) ([]string, string) {
			f := filepath.Join(t.TempDir(), "not-a-folder")
			os.WriteFile(f, nil, 0o644)
			return []string{"C4_STORE=" + f}, f
		}},
		{"C4_STORE is under a folder that can't be read", func(t *testing.T, home string) ([]string, string) {
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("a folder mode 000 is not unreadable here")
			}
			locked := filepath.Join(t.TempDir(), "locked")
			os.Mkdir(locked, 0o755)
			os.Chmod(locked, 0)
			t.Cleanup(func() { os.Chmod(locked, 0o755) })
			p := filepath.Join(locked, "store")
			return []string{"C4_STORE=" + p}, p
		}},
		{"the config file's store is a relative path", func(t *testing.T, home string) ([]string, string) {
			// Core refuses a relative store path in the config file, which
			// has no current folder; a relative C4_STORE stays relative to
			// where the command runs, by design, so the config file is the
			// case. The subprocess gets this home with C4_STORE unset.
			cfg := filepath.Join(home, ".c4", "config")
			os.MkdirAll(filepath.Dir(cfg), 0o755)
			os.WriteFile(cfg, []byte("store = relative/store\n"), 0o644)
			// The probe reads the same config: HOME (and USERPROFILE) point
			// at that home and C4_STORE is unset, in this process, for the
			// probe only. os.Setenv, not t.Setenv: c4git builds with Go 1.16.
			restore := map[string]*string{}
			for _, k := range []string{"HOME", "USERPROFILE", "C4_STORE"} {
				if v, ok := os.LookupEnv(k); ok {
					v := v
					restore[k] = &v
				} else {
					restore[k] = nil
				}
			}
			os.Setenv("HOME", home)
			os.Setenv("USERPROFILE", home)
			os.Unsetenv("C4_STORE")
			_, statErr := os.Stat("relative")
			_, err := c4store.OpenConfigured()
			if os.IsNotExist(statErr) {
				os.RemoveAll("relative")
			}
			for k, v := range restore {
				if v == nil {
					os.Unsetenv(k)
				} else {
					os.Setenv(k, *v)
				}
			}
			if err == nil {
				t.Skip("core at c4git's pin opens a relative store path from the config file; this case runs once the pinned core refuses one")
			}
			return nil, "relative/store"
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin, repo, home, env := storeEnv(t)
			add, names := c.setup(t, home)
			env = append(env, add...)
			local := filepath.Join(repo, ".c4", "store")
			for _, cmd := range []struct {
				args  []string
				input string
			}{
				{[]string{"clean", "shot.exr"}, "picture bytes\n"},
				{[]string{"smudge", "shot.exr"}, pointer},
				{[]string{"status"}, ""},
				{[]string{"verify"}, ""},
				{[]string{"gc"}, ""},
			} {
				out, code := run(t, repo, env, cmd.input, bin, cmd.args...)
				if code == 0 {
					t.Errorf("c4git %s: exit 0, want a refusal:\n%s", cmd.args[0], out)
				}
				if !strings.Contains(out, "configured content store") || !strings.Contains(out, names) {
					t.Errorf("c4git %s: does not say the configured store %q can't be opened:\n%s", cmd.args[0], names, out)
				}
				if strings.Contains(out, "using repo-local store") {
					t.Errorf("c4git %s: fell back to the repo-local store:\n%s", cmd.args[0], out)
				}
			}
			if n := objects(t, local); n != 0 {
				t.Errorf("%d objects stored in the repo-local store", n)
			}
			// Through git, with filter.c4.required, the refused clean fails the add.
			os.WriteFile(filepath.Join(repo, "shot.exr"), []byte("picture bytes\n"), 0o644)
			if out, code := run(t, repo, env, "", "git", "add", "shot.exr"); code == 0 {
				t.Errorf("git add: exit 0 with the store refused:\n%s", out)
			}
			if n := objects(t, local); n != 0 {
				t.Errorf("git add stored %d objects in the repo-local store", n)
			}
		})
	}
}

func TestNoStoreConfiguredUsesTheRepoLocalStore(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	bin, repo, _, env := storeEnv(t)
	out, code := run(t, repo, env, "picture bytes\n", bin, "clean", "shot.exr")
	if code != 0 || !strings.HasPrefix(out, "c4") {
		t.Fatalf("clean: exit %d:\n%s", code, out)
	}
	if n := objects(t, filepath.Join(repo, ".c4", "store")); n != 1 {
		t.Errorf("%d objects in the repo-local store, want 1", n)
	}
	for _, sub := range []string{"status", "verify"} {
		out, code := run(t, repo, env, "", bin, sub)
		if code != 0 || !strings.Contains(out, "using repo-local store") {
			t.Errorf("%s: exit %d, want 0 saying it uses the repo-local store:\n%s", sub, code, out)
		}
	}
	if out, code := run(t, repo, env, pointer, bin, "smudge", "shot.exr"); code != 0 || out != "picture bytes\n" {
		t.Errorf("smudge: exit %d, %q", code, out)
	}
}

// A store that opens and lacks the object is not a refusal: smudge warns,
// writes the C4 ID through and exits 0, so a fresh clone checks out (its
// files stay C4 IDs until the content arrives), whether the store is the
// repo-local one or a configured one. Unchanged since 1.0.27.
func TestSmudgeOfAbsentObjectPassesTheIDThrough(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	absent := c4.Identify(strings.NewReader("bytes no store holds\n")).String()
	for _, configured := range []bool{false, true} {
		bin, repo, _, env := storeEnv(t)
		if configured {
			env = append(env, "C4_STORE="+filepath.Join(t.TempDir(), "shared"))
		}
		out, code := run(t, repo, env, absent, bin, "smudge", "shot.exr")
		if code != 0 {
			t.Errorf("configured=%v: exit %d, want 0:\n%s", configured, code, out)
		}
		if !strings.Contains(out, absent) || !strings.Contains(out, "content not found") {
			t.Errorf("configured=%v: want the C4 ID written through with a warning, got:\n%s", configured, out)
		}
	}
}

// A first entry that is not a local path is not a store c4git uses: the
// repo-local store is used, as the README says, as on 1.0.27. clean and
// smudge say nothing; status and verify say "using repo-local store".
func TestNonLocalFirstEntryUsesTheRepoLocalStore(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	for _, creds := range []bool{false, true} {
		bin, repo, home, env := storeEnv(t)
		os.MkdirAll(filepath.Join(home, ".c4"), 0o755)
		os.WriteFile(filepath.Join(home, ".c4", "config"), []byte("store = s3://c4-test-bucket/objects\n"), 0o644)
		if creds {
			env = append(env, "AWS_ACCESS_KEY_ID=x", "AWS_SECRET_ACCESS_KEY=y")
		}
		os.WriteFile(filepath.Join(repo, "shot.exr"), []byte("picture bytes\n"), 0o644)
		if out, code := run(t, repo, env, "", "git", "add", "shot.exr"); code != 0 {
			t.Fatalf("creds=%v: git add: exit %d:\n%s", creds, code, out)
		}
		if n := objects(t, filepath.Join(repo, ".c4", "store")); n != 1 {
			t.Errorf("creds=%v: %d objects in the repo-local store, want 1", creds, n)
		}
		if out, code := run(t, repo, env, "picture bytes\n", bin, "clean", "shot.exr"); code != 0 || out != pointer {
			t.Errorf("creds=%v: clean: exit %d, %q, want the C4 ID alone", creds, code, out)
		}
		if out, code := run(t, repo, env, pointer, bin, "smudge", "shot.exr"); code != 0 || out != "picture bytes\n" {
			t.Errorf("creds=%v: smudge: exit %d, %q", creds, code, out)
		}
		for _, sub := range []string{"status", "verify"} {
			if out, code := run(t, repo, env, "", bin, sub); code != 0 || !strings.Contains(out, "using repo-local store") {
				t.Errorf("creds=%v: %s: exit %d, want 0 saying repo-local:\n%s", creds, sub, code, out)
			}
		}
	}
}

// A store folder that exists and can't be written was never a fallback:
// clean fails writing to it, git add fails, and nothing goes to the
// repo-local store. Pinned so it stays so.
func TestUnwritableStoreFolderFailsTheAdd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder mode 555 is not unwritable here")
	}
	_, repo, _, env := storeEnv(t)
	store := filepath.Join(t.TempDir(), "store")
	os.Mkdir(store, 0o555)
	t.Cleanup(func() { os.Chmod(store, 0o755) })
	env = append(env, "C4_STORE="+store)
	os.WriteFile(filepath.Join(repo, "shot.exr"), []byte("picture bytes\n"), 0o644)
	if out, code := run(t, repo, env, "", "git", "add", "shot.exr"); code == 0 {
		t.Errorf("git add: exit 0 with an unwritable store:\n%s", out)
	}
	if n := objects(t, filepath.Join(repo, ".c4", "store")); n != 0 {
		t.Errorf("%d objects in the repo-local store, want 0", n)
	}
}
