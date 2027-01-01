package main

import (
	"testing"

	"github.com/symplegate/symplegate/internal/finding"
	"github.com/symplegate/symplegate/internal/sitedata"
)

// TestSiteDataCommands compares site/data/cli with the data of the
// commands of spg, which the command pages of the documentation site show
// (spec 012, Generated pages); SPG_UPDATE_GOLDEN=1 writes it, as make
// site-data does. It lives here because only package main builds the
// command tree.
func TestSiteDataCommands(t *testing.T) {
	const dir = "../../site/data/cli"
	files, err := sitedata.Commands(newRootCommand())
	if err != nil {
		t.Fatal(err)
	}
	if updateGolden {
		if err := sitedata.Write(dir, files); err != nil {
			t.Fatal(err)
		}
		return
	}
	diffs, err := sitedata.Check(dir, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diffs {
		t.Errorf("site/data/cli/%s; run make site-data", d)
	}
}

// TestSiteDataFindings compares site/data/findings with the registry of
// codes, which the page Findings shows (spec 012, Generated pages). It lives
// here because only package main links every package that defines codes.
func TestSiteDataFindings(t *testing.T) {
	const dir = "../../site/data/findings"
	files, err := sitedata.Findings(finding.Defined())
	if err != nil {
		t.Fatal(err)
	}
	if updateGolden {
		if err := sitedata.Write(dir, files); err != nil {
			t.Fatal(err)
		}
		return
	}
	diffs, err := sitedata.Check(dir, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diffs {
		t.Errorf("site/data/findings/%s; run make site-data", d)
	}
}

// TestOnceAnnotation checks that spg marks its options with the name that
// the generator reads.
func TestOnceAnnotation(t *testing.T) {
	if onceAnnotation != sitedata.OnceAnnotation {
		t.Errorf("onceAnnotation is %q, sitedata reads %q", onceAnnotation, sitedata.OnceAnnotation)
	}
}
