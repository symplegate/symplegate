//go:build unix

package ci_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	// Git sets GIT_DIR for a hook, and the repositories of the tests would then be
	// this one.
	if local, err := exec.Command("git", "rev-parse", "--local-env-vars").Output(); err == nil {
		for name := range strings.FieldsSeq(string(local)) {
			os.Unsetenv(name)
		}
	}
	os.Exit(m.Run())
}

// script returns the path of a script. It reads the file, because go test
// uses a cached result again unless a file that the test read has changed.
func script(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("../../scripts", name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// newRepository enters a new Git repository. It returns a function that runs
// a program there, fails the test if the program fails, and returns what it
// prints.
func newRepository(t *testing.T) func(name string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Chdir(t.TempDir())
	run := func(name string, args ...string) string {
		t.Helper()
		out, ok := command(name, args...)
		if !ok {
			t.Fatalf("%s %q fails:\n%s", name, args, out)
		}
		return out
	}
	run("git", "init", "-q")
	return run
}

// command runs a program without the user's Git configuration. It returns
// what the program prints and whether it succeeds.
func command(name string, args ...string) (string, bool) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err == nil
}
