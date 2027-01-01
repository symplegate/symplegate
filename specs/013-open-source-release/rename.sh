#!/bin/sh
# Renames Gatewright to Symplegate in the working tree (spec 013, plan, Renaming):
#
#   sh specs/013-open-source-release/rename.sh names
#   sh specs/013-open-source-release/rename.sh derived
#
# names replaces the old names in the tracked files and in their paths. derived
# builds again what follows from them: the order of imports and requirements, the
# golden files, the golden bundle, the examples and the data of the site. Each wants
# a clean working tree, stages its result and commits nothing. The script runs on
# macOS and Linux and needs perl and the Go of .tool-versions.
#
# names also converts a branch that was open during the rename. A second run
# changes nothing.
set -eu

cd "$(git rev-parse --show-toplevel)"
# This directory tells the history of the old name. Everything else is replaced,
# but for the lines that name both names: those are written by hand.
here=specs/013-open-source-release

[ -z "$(git status --porcelain)" ] || { echo "rename: the working tree has changes; commit them first" >&2; exit 1; }

names() {
	# The longer forms come first. The last row is hex: the made-up digests of the
	# tests spell out names such as gwr-client-contract.
	git ls-files -z -- ":!$here" | xargs -0 perl -e '
		for my $file (@ARGV) {
			next if -l $file or not -f $file;
			open my $in, "<:raw", $file or die "$file: $!";
			my @lines = <$in>;
			close $in;
			my $changed = 0;
			for (@lines) {
				next if /symplegate/i and /gatewright|gwr/i;
				my $old = $_;
				# The short name is read letter by letter: a gwr, but an spg. In the tests
				# of the renderer, "a gwr.cors" is a policy with the name a.
				s/\b([Aa]) (?=[`"\x27(*\[]*(?:gwr|GWR)(?!\.\w))/$1n /g;
				s{ghcr\.io/andreaseri/gatewright}{ghcr.io/symplegate}g;
				s{andreaseri\.github\.io/gatewright}{symplegate.org}g;
				s{localhost:1313/gatewright/}{localhost:1313/}g;
				s{andreaseri/gatewright}{symplegate/symplegate}g;
				s/gatewright/symplegate/g;
				s/Gatewright/Symplegate/g;
				s/GATEWRIGHT/SYMPLEGATE/g;
				s/gwr/spg/g;
				s/Gwr/Spg/g;
				s/GWR/SPG/g;
				s/6777722d/7370672d/g;
				$changed = 1 if $_ ne $old;
			}
			next unless $changed;
			# Written in place, so the file keeps its mode.
			open my $out, ">:raw", $file or die "$file: $!";
			print $out @lines;
			close $out or die "$file: $!";
		}'

	# Each file moves on its own: a directory can hold some of the old names and
	# a directory of the new one must not swallow another.
	git ls-files -z -- ":!$here" | perl -0 -ne '
		chomp;
		my $new = $_;
		$new =~ s/gatewright/symplegate/g;
		$new =~ s/gwr/spg/g;
		$new =~ s/6777722d/7370672d/g;
		next if $new eq $_;
		die "rename: $new exists\n" if -e $new;
		(my $dir = $new) =~ s{/[^/]*$}{};
		unless ($made{$dir}++) { system("mkdir", "-p", $dir) == 0 or die "rename: mkdir $dir\n" }
		rename $_, $new or die "rename: $_: $!\n";'
	find . -name .git -prune -o -type d -empty -print | grep -E 'gatewright|gwr' | while read -r dir; do rmdir -p "$dir" 2>/dev/null || :; done
	git add -A
}

derived() {
	gofmt -w $(git ls-files '*.go')
	# Sorts the requirements of a module that needs another one of this repository.
	# The module of the site names only its theme, which tidy would remove.
	for module in . wasm sdk; do
		[ ! -f $module/go.mod ] || (cd $module && go mod tidy)
	done
	go build ./...
	# Named by the digests of their content. The bundle of a release never changes
	# after the release, and there is none yet.
	rm -rf testdata/bundles/0.1.0
	sh scripts/golden-bundle.sh 0.1.0
	make golden-update
	SPG_UPDATE_GOLDEN=1 go test -count=1 -run '^TestSiteExamples' ./cmd/spg
	make site-data
	git add -A

	# Some pages tell the reader to type a digest that an example prints. No test
	# compares the two. The old and the new digest stand in the same place of the
	# output.
	dir=$(mktemp -d)
	trap 'rm -rf "$dir"' EXIT
	git diff --cached --no-renames -U0 -- 'site/examples/*.txt' | perl -ne '
		sub pair {
			print "$old[$_] $new[$_]\n" for grep { $old[$_] ne $new[$_] } @old == @new ? 0 .. $#old : ();
			@old = @new = ();
		}
		pair() if /^(@@|diff )/;
		push @old, /sha256:([0-9a-f]{64})/g if /^-[^-]/;
		push @new, /sha256:([0-9a-f]{64})/g if /^\+[^+]/;
		END { pair() }' | sort -u >"$dir/digests"
	git ls-files -z site/content | DIGESTS=$dir/digests xargs -0 perl -i -pe '
		BEGIN { open my $in, "<", $ENV{DIGESTS} or die; while (<$in>) { my ($old, $new) = split; $new{$old} = $new } }
		s/(?<=sha256:)([0-9a-f]{64})/$new{$1} \/\/ $1/ge;'
	git add -A

	# What is left is for a person: a digest that no file built here holds any more.
	git diff --cached --no-renames -U0 | perl -ne '
		while (/\b([0-9a-f]{12})[0-9a-f]*\b/g) { /^-/ ? $old{$1}++ : /^\+/ ? $new{$1}++ : 0 }
		END { print "$_\n" for grep { /[a-f]/ and /[0-9]/ and not $new{$_} } sort keys %old }' >"$dir/gone"
	if [ -s "$dir/gone" ] && git grep -naF -f "$dir/gone" -- ":!$here" | cut -c1-200; then
		echo "rename: these lines still state a digest that has changed" >&2
	fi
}

case ${1:-} in
names) names ;;
derived) derived ;;
*)
	echo "usage: rename.sh names|derived" >&2
	exit 2
	;;
esac
