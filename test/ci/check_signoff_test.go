//go:build unix

package ci_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckSignoff guards the check of the sign-off (spec 013, criterion 4).
func TestCheckSignoff(t *testing.T) {
	script := script(t, "check-signoff.sh")
	run := newRepository(t)
	t.Setenv("TZ", "America/New_York") // times must not compare in the zone of the machine
	const before, start, after = "2027-01-01T10:00:00Z", "2027-01-01T12:00:00Z", "2027-01-01T14:00:00Z"
	// commit makes a commit that changes no file.
	commit := func(message, author, date string) {
		t.Helper()
		run("git", "commit", "-q", "--allow-empty", "-m", message, "--author", author, "--date", date)
	}
	is := func(what, opened, want string) {
		t.Helper()
		out, ok := command("sh", script, "main", "HEAD", opened)
		if ok != (want == "") || !strings.Contains(out, want) {
			t.Errorf("%s: passes: %v, want %q\n%s", what, ok, want, out)
		}
	}
	const ada = "Ada <ada@example.com>"
	const unsigned = "These commits have no sign-off"

	run("git", "checkout", "-q", "-b", "main")
	commit("first", ada, before)
	run("git", "update-ref", "refs/remotes/origin/main", "main")
	run("git", "checkout", "-q", "-b", "work")
	commit("x", ada, after)
	is("before main has the check", after, "")

	// The check comes to main with a merge, and its time counts, not that of the
	// commit in it.
	run("git", "checkout", "-q", "-b", "check", "main")
	if err := os.Mkdir("scripts", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("scripts", "check-signoff.sh"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	run("git", "add", "-A")
	commit("the check", ada, before)
	run("git", "checkout", "-q", "main")
	t.Setenv("GIT_COMMITTER_DATE", start)
	run("git", "merge", "-q", "--no-ff", "-m", "x", "check")
	t.Setenv("GIT_COMMITTER_DATE", after)
	run("git", "update-ref", "refs/remotes/origin/main", "main")

	for _, tt := range []struct{ name, author, date, message, opened, want string }{
		{"no sign-off", ada, after, "x", after, unsigned},
		{"no sign-off, without a time of the pull request", ada, after, "x", "", unsigned},
		{"a pull request that was open before", ada, after, "x", before, ""},
		{"a commit that was written before", ada, before, "x", after, ""},
		{"another time zone", ada, "2027-01-01T13:30:00+02:00", "x", after, ""},
		{"a sign-off of the author", ada, after, "x\n\nSigned-off-by: Ada <ada@example.com>", after, ""},
		{"in other letters", ada, after, "x\n\nsigned-off-by: ada <Ada@Example.com>", after, ""},
		{"an author with capitals in the address", "Ada <Ada@Example.com>", after, "x\n\nSigned-off-by: Ada <ada@example.com>", after, ""},
		{"before other lines", ada, after, "x\n\nSigned-off-by: Ada <ada@example.com>\n\nmore", after, ""},
		{"a sign-off of the committer", ada, after, "x\n\nSigned-off-by: a <a@example.com>", after, ""},
		{"a sign-off of someone else", ada, after, "x\n\nSigned-off-by: Bob <bob@example.com>", after, unsigned},
		{"in the middle of a line", ada, after, "x\n\nIt has Signed-off-by: Ada <ada@example.com>", after, unsigned},
		{"an address that only begins like it", ada, after, "x\n\nSigned-off-by: Ada <ada@example.com.org>", after, unsigned},
		{"no address", ada, after, "x\n\nSigned-off-by: Ada", after, unsigned},
		{"a program that signs", "Claude <noreply@anthropic.com>", after, "x\n\nSigned-off-by: Claude <noreply@anthropic.com>", after, unsigned},
		{"a person who signs for a program", "Claude <noreply@anthropic.com>", after, "x\n\nSigned-off-by: a <a@example.com>", after, ""},
		{"Dependabot", "dependabot[bot] <49699333+dependabot[bot]@users.noreply.github.com>", after, "x\n\nSigned-off-by: dependabot[bot] <support@github.com>", after, ""},
		{"the address of Dependabot under another author", ada, after, "x\n\nSigned-off-by: dependabot[bot] <support@github.com>", after, unsigned},
	} {
		run("git", "checkout", "-q", "-B", "work", "main")
		commit(tt.message, tt.author, tt.date)
		is(tt.name, tt.opened, tt.want)
	}

	run("git", "checkout", "-q", "-B", "work", "main")
	run("env", "GIT_COMMITTER_EMAIL=noreply@github.com", "git", "commit", "-q", "--allow-empty", "--author", ada, "--date", after,
		"-m", "x\n\nSigned-off-by: Ada <noreply@github.com>")
	is("the address of GitHub as the committer", after, unsigned)

	t.Setenv("GIT_AUTHOR_DATE", after) // of the merge
	// Every commit counts, a merge does not, and only the commits without a sign-off
	// are named.
	run("git", "checkout", "-q", "-B", "work", "main")
	commit("one\n\nSigned-off-by: Ada <ada@example.com>", ada, after)
	commit("two", ada, after)
	commit("three\n\nSigned-off-by: Ada <ada@example.com>", ada, after)
	run("git", "checkout", "-q", "main")
	commit("on main", ada, after)
	run("git", "checkout", "-q", "work")
	run("git", "merge", "-q", "--no-ff", "-m", "a merge", "main")
	is("the second of three", after, " two (Ada)")
	out, _ := command("sh", script, "main", "HEAD", after)
	for _, name := range []string{" one ", " three ", " on main ", " a merge "} {
		if strings.Contains(out, name) {
			t.Errorf("it names%s\n%s", name, out)
		}
	}

	// The command that it proposes helps.
	_, proposed, _ := strings.Cut(out, "git rebase --signoff ")
	run("git", "rebase", "-q", "--signoff", proposed)
	is("after git rebase --signoff", after, "")

	if out, ok := command("sh", script, "nope", "HEAD", after); ok {
		t.Errorf("an unknown commit passes:\n%s", out)
	}
	run("git", "update-ref", "-d", "refs/remotes/origin/main")
	if out, ok := command("sh", script, "main", "HEAD", after); ok {
		t.Errorf("a clone without main passes:\n%s", out)
	}
}
