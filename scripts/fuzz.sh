#!/bin/sh
# Runs fuzz targets for a short time each (spec 010, plan, Fuzzing):
#
#   FUZZ_PKGS   the packages whose targets run, as patterns from the root
#               of the repository; ./... for every target
#   FUZZTIME    how long each target runs, 5s
#   FUZZ_BASE   a commit: only the targets run that the changes since its
#               merge base with HEAD reach
#
# A change reaches a package if a changed file lies below the directory of
# a package that it depends on with its tests, which holds its testdata/ and
# the files it embeds. The targets of internal/oas also read the OpenAPI
# documents below testdata/ and the tables below testdata/oas/. go test
# -fuzz takes one target, so the targets run one after the other. A failure
# prints the inputs that the fuzzer wrote to testdata/fuzz/, so the log
# alone reproduces it.
set -eu

cd "$(dirname "$0")/.."
packages=${FUZZ_PKGS:-./...}
fuzztime=${FUZZTIME:-5s}
base=${FUZZ_BASE:-}
root=$PWD
module=$(go list -m -f '{{.Path}}')
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above

# The targets, one line each: the package as a path from the root, and the
# name of the target.
# shellcheck disable=SC2086 # FUZZ_PKGS is a list of patterns
go list -f '{{range .TestGoFiles}}{{$.ImportPath}} {{$.Dir}}/{{.}}
{{end}}{{range .XTestGoFiles}}{{$.ImportPath}} {{$.Dir}}/{{.}}
{{end}}' $packages >"$dir/files"
while read -r pkg file; do
	sed -n "s|^func \(Fuzz[A-Za-z0-9_]*\)(.*|.${pkg#"$module"} \1|p" "$file"
done <"$dir/files" | sort -u >"$dir/targets"

if [ -z "$base" ]; then
	cp "$dir/targets" "$dir/run"
else
	unreadable() {
		echo "fuzz: cannot read the changes since $base"
		exit 1
	}
	git rev-parse --verify --quiet "$base^{commit}" >/dev/null || unreadable
	since=$(git merge-base "$base" HEAD) || unreadable
	git diff --name-only --no-renames "$since" HEAD >"$dir/changed" || unreadable
	# A run on a working tree also counts what is not committed.
	git diff --name-only --no-renames HEAD >>"$dir/changed" || unreadable
	git ls-files --others --exclude-standard >>"$dir/changed" || unreadable
	# The version of Go, the modules and this script reach every target.
	if grep -q -x -E '\.tool-versions|go\.(mod|sum)|(sdk|third_party/[^/]+)/go\.(mod|sum)|scripts/fuzz\.sh' "$dir/changed"; then
		cp "$dir/targets" "$dir/run"
	fi
	cut -d ' ' -f 1 "$dir/targets" | uniq >"$dir/packages"
	# The files below testdata/ that the targets of internal/oas read: the
	# tables below testdata/oas/, and each JSON or YAML file that holds an
	# OpenAPI document now or held one at the base. The targets read a file
	# whose top level has the key openapi; the pattern finds a little more.
	# A file that does not exist now or at the base matches nothing there.
	openapi="^[{]?[\"']?openapi[\"']?[[:space:]]*:|\"openapi\"[[:space:]]*:"
	grep '^testdata/oas/' "$dir/changed" >"$dir/documents" || :
	grep -i -E '^testdata/.*\.(json|ya?ml)$' "$dir/changed" | tr '\n' '\0' >"$dir/data" || :
	if [ -s "$dir/data" ]; then
		xargs -0 grep -l -E "$openapi" -- <"$dir/data" 2>/dev/null >>"$dir/documents" || :
		xargs -0 git --literal-pathspecs grep -l -E "$openapi" "$since" -- <"$dir/data" |
			sed "s|^$since:||" >>"$dir/documents" || :
	fi
	[ -s "$dir/run" ] || while read -r pkg; do
		case $pkg in
		./internal/oas) documents=$dir/documents ;;
		*) documents=/dev/null ;;
		esac
		go list -deps -test -f '{{if not .Standard}}{{.Dir}}{{end}}' "$pkg" >"$dir/deps"
		by=$(awk -v root="$root/" -v changed="$dir/changed" -v documents="$documents" '
			BEGIN {
				while ((getline f < changed) > 0) if (f != "") files[++n] = f
				while ((getline f < documents) > 0) reads[f] = 1
			}
			index($0, root) == 1 { dirs[substr($0, length(root) + 1)] = 1 }
			END {
				for (i = 1; i <= n; i++) {
					f = files[i]
					found = f in reads
					for (x in dirs) found = found || index(f, x "/") == 1
					if (found) { print f; exit }
				}
			}' "$dir/deps")
		if [ -n "$by" ]; then
			echo "fuzz: $by reaches $pkg"
			awk -v pkg="$pkg" '$1 == pkg' "$dir/targets" >>"$dir/run"
		fi
	done <"$dir/packages"
fi

if [ ! -s "$dir/run" ]; then
	if [ -n "$base" ]; then
		echo "fuzz: no target reached by the changes since $base"
	else
		echo "fuzz: no target in $packages"
	fi
	exit 0
fi
echo "fuzz: $(wc -l <"$dir/run" | tr -d ' ') of $(wc -l <"$dir/targets" | tr -d ' ') targets, for $fuzztime each"
failed=
while read -r pkg name; do
	echo "fuzz: $name in $pkg"
	go test -run '^$' -fuzz "^$name\$" -fuzztime "$fuzztime" "$pkg" </dev/null || failed="$failed $name in $pkg,"
done <"$dir/run"
if [ -n "$failed" ]; then
	echo "fuzz: failed:${failed%,}"
	git status --porcelain --untracked-files=all | sed -n 's|^?? \(.*/testdata/fuzz/.*\)|\1|p' | while read -r f; do
		echo "--- $f"
		cat "$f"
	done
	exit 1
fi
