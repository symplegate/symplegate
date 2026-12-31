//go:build unix

package ci_test

import (
	"strings"
	"testing"
)

// TestCheckSignoff guards the check of the sign-off (spec 013, criterion 4).
func TestCheckSignoff(t *testing.T) {
	script := script(t, "check-signoff.sh")
	run := newRepository(t)
	// commit makes a commit that changes no file.
	commit := func(message, author string) {
		t.Helper()
		run("git", "commit", "-q", "--allow-empty", "-m", message, "--author", author)
	}
	is := func(what, want string) {
		t.Helper()
		out, ok := command("sh", script, "main", "HEAD")
		if ok != (want == "") || !strings.Contains(out, want) {
			t.Errorf("%s: passes: %v, want %q\n%s", what, ok, want, out)
		}
	}
	const ada = "Ada <ada@example.com>"
	const unsigned = "These commits have no sign-off"

	run("git", "checkout", "-q", "-b", "main")
	commit("first", ada)

	for _, tt := range []struct{ name, author, message, want string }{
		{"no sign-off", ada, "x", unsigned},
		{"a sign-off of the author", ada, "x\n\nSigned-off-by: Ada <ada@example.com>", ""},
		{"in other letters", ada, "x\n\nsigned-off-by: ada <Ada@Example.com>", ""},
		{"an author with capitals in the address", "Ada <Ada@Example.com>", "x\n\nSigned-off-by: Ada <ada@example.com>", ""},
		{"before other lines", ada, "x\n\nSigned-off-by: Ada <ada@example.com>\n\nmore", ""},
		{"a sign-off of the committer", ada, "x\n\nSigned-off-by: a <a@example.com>", ""},
		{"a sign-off of someone else", ada, "x\n\nSigned-off-by: Bob <bob@example.com>", unsigned},
		{"in the middle of a line", ada, "x\n\nIt has Signed-off-by: Ada <ada@example.com>", unsigned},
		{"an address that only begins like it", ada, "x\n\nSigned-off-by: Ada <ada@example.com.org>", unsigned},
		{"no address", ada, "x\n\nSigned-off-by: Ada", unsigned},
		{"a program that signs", "Claude <noreply@anthropic.com>", "x\n\nSigned-off-by: Claude <noreply@anthropic.com>", unsigned},
		{"a person who signs for a program", "Claude <noreply@anthropic.com>", "x\n\nSigned-off-by: a <a@example.com>", ""},
		{"Dependabot", "dependabot[bot] <49699333+dependabot[bot]@users.noreply.github.com>", "x\n\nSigned-off-by: dependabot[bot] <support@github.com>", ""},
		{"the address of Dependabot under another author", ada, "x\n\nSigned-off-by: dependabot[bot] <support@github.com>", unsigned},
	} {
		run("git", "checkout", "-q", "-B", "work", "main")
		commit(tt.message, tt.author)
		is(tt.name, tt.want)
	}

	run("git", "checkout", "-q", "-B", "work", "main")
	run("env", "GIT_COMMITTER_EMAIL=noreply@github.com", "git", "commit", "-q", "--allow-empty", "--author", ada,
		"-m", "x\n\nSigned-off-by: Ada <noreply@github.com>")
	is("the address of GitHub as the committer", unsigned)

	// Every commit counts, a merge does not, and only the commits without a sign-off
	// are named.
	run("git", "checkout", "-q", "-B", "work", "main")
	commit("one\n\nSigned-off-by: Ada <ada@example.com>", ada)
	commit("two", ada)
	commit("three\n\nSigned-off-by: Ada <ada@example.com>", ada)
	run("git", "checkout", "-q", "main")
	commit("on main", ada)
	run("git", "checkout", "-q", "work")
	run("git", "merge", "-q", "--no-ff", "-m", "a merge", "main")
	is("the second of three", " two (Ada)")
	out, _ := command("sh", script, "main", "HEAD")
	for _, name := range []string{" one ", " three ", " on main ", " a merge "} {
		if strings.Contains(out, name) {
			t.Errorf("it names%s\n%s", name, out)
		}
	}

	// The command that it proposes helps.
	_, proposed, _ := strings.Cut(out, "git rebase --signoff ")
	run("git", "rebase", "-q", "--signoff", proposed)
	is("after git rebase --signoff", "")

	if out, ok := command("sh", script, "nope", "HEAD"); ok {
		t.Errorf("an unknown commit passes:\n%s", out)
	}
}
