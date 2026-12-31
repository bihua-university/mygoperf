package mygoperf_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"
	"golang.org/x/tools/go/analysis/checker"
	"golang.org/x/tools/go/packages"

	"github.com/bihua-university/mygoperf"
	"github.com/bihua-university/mygoperf/internal/testutil"
)

var checkIDRE = regexp.MustCompile(`^MP[1-5]\d{3}$`)

func TestSuiteValid(t *testing.T) {
	if err := analysis.Validate(mygoperf.Suite); err != nil {
		t.Fatalf("analysis.Validate(Suite) failed: %v", err)
	}
	wantCodes := []string{
		"MP1000", "MP1001", "MP1002", "MP1003",
		"MP2000", "MP2001", "MP2002",
		"MP3000", "MP3001", "MP3002",
		"MP4000", "MP4001", "MP4002",
		"MP5000", "MP5001",
	}
	if len(mygoperf.Suite) != len(wantCodes) {
		t.Fatalf("len(Suite) = %d, want %d", len(mygoperf.Suite), len(wantCodes))
	}
	if len(mygoperf.ByCode) != len(wantCodes) {
		t.Fatalf("len(ByCode) = %d, want %d", len(mygoperf.ByCode), len(wantCodes))
	}
	for i, code := range wantCodes {
		an, ok := mygoperf.ByCode[code]
		if !ok || an == nil {
			t.Errorf("ByCode missing %s", code)
			continue
		}
		if an.Name != code {
			t.Errorf("Analyzer.Name = %q, want %q", an.Name, code)
		}
		if !checkIDRE.MatchString(an.Name) {
			t.Errorf("Analyzer.Name %q does not match MP[1-5]xxx", an.Name)
		}
		if !strings.HasSuffix(an.URL, "#"+code) {
			t.Errorf("Analyzer.URL = %q, want suffix #%s", an.URL, code)
		}
		if mygoperf.Suite[i] != an {
			t.Errorf("Suite[%d] = %s, want %s", i, mygoperf.Suite[i].Name, code)
		}
	}

	// Verify category slices partition Suite cleanly.
	var fromCats []*analysis.Analyzer
	fromCats = append(fromCats, mygoperf.MP1...)
	fromCats = append(fromCats, mygoperf.MP2...)
	fromCats = append(fromCats, mygoperf.MP3...)
	fromCats = append(fromCats, mygoperf.MP4...)
	fromCats = append(fromCats, mygoperf.MP5...)
	if !slices.Equal(fromCats, mygoperf.Suite) {
		t.Errorf("category slices MP1..MP5 do not match Suite")
	}
}

func TestCleanPackageWithAllAnalyzers(t *testing.T) {
	testdata := testutil.TestData(t)
	for _, an := range mygoperf.Suite {
		t.Run(an.Name, func(t *testing.T) {
			analysistest.Run(t, testdata, an, "./clean")
		})
	}
}

// TestFullSuiteCrossAnalyzerInteractions runs all 15 analyzers simultaneously
// in parallel via checker.Analyze (the engine backing multichecker) against
// real github.com/egoist/mygo packages and checks:
//   - zero errors and zero diagnostics on clean, mp5/mp5001/noui, and mygo ui/reactive pkgs
//   - expected cross-rule interactions (MP1000+MP1001 on chained Field in OnClick;
//     MP4002 without MP4000 on single dynamic property; MP4000/MP4002 without
//     duplicate MP4001 on constant bundles / pure When)
//   - zero unexpected cross-rule false positives across all mp1..mp5 test packages.
func TestFullSuiteCrossAnalyzerInteractions(t *testing.T) {
	testdata := testutil.TestData(t)
	cfg := &packages.Config{
		Mode: packages.LoadAllSyntax,
		Dir:  testdata,
		Env: append(os.Environ(),
			"GO111MODULE=on",
			"GOWORK=off",
		),
	}
	patterns := []string{
		"./clean",
		"./mp1/...",
		"./mp2/...",
		"./mp3/...",
		"./mp4/...",
		"./mp5/...",
		"github.com/egoist/mygo/ui",
		"github.com/egoist/mygo/internal/reactive",
	}
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		t.Fatalf("packages.Load: %v", err)
	}
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			t.Fatalf("package %s load errors: %v", pkg.PkgPath, pkg.Errors)
		}
	}

	graph, err := checker.Analyze(mygoperf.Suite, pkgs, &checker.Options{SanityCheck: true})
	if err != nil {
		t.Fatalf("checker.Analyze: %v", err)
	}

	const mod = "example.com/mygoperftest/"
	// Expected cross-analyzer diagnostics by package -> check ID -> expected count.
	expectedCross := map[string]map[string]int{
		mod + "mp1/mp1000": {"MP1001": 1}, // root.Field(...).Update(...) inside OnClick
		mod + "mp4/mp4000": {"MP4002": 1}, // s.Dynamic(func() { return s.TextColor(bg.Get()) })
	}
	primaryForPkg := map[string]string{
		mod + "mp1/mp1000":         "MP1000",
		mod + "mp1/mp1001":         "MP1001",
		mod + "mp1/mp1002":         "MP1002",
		mod + "mp1/mp1003":         "MP1003",
		mod + "mp2/mp2000":         "MP2000",
		mod + "mp2/mp2001":         "MP2001",
		mod + "mp2/mp2002":         "MP2002",
		mod + "mp3/mp3000":         "MP3000",
		mod + "mp3/mp3001":         "MP3001",
		mod + "mp3/mp3002":         "MP3002",
		mod + "mp4/mp4000":         "MP4000",
		mod + "mp4/mp4001":         "MP4001",
		mod + "mp4/mp4002":         "MP4002",
		mod + "mp5/mp5000":         "MP5000",
		mod + "mp5/mp5001":         "MP5001",
		mod + "mp5/mp5001/blankui": "MP5001",
	}

	crossSeen := map[string]map[string]int{}
	for _, root := range graph.Roots {
		if root.Err != nil {
			t.Errorf("%s: error: %v", root, root.Err)
			continue
		}
		pkgPath := root.Package.PkgPath
		anName := root.Analyzer.Name

		// Verify every diagnostic carries its MPxxxx Category, trailing (MPxxxx), and hint.
		for _, d := range root.Diagnostics {
			if d.Category != anName || !checkIDRE.MatchString(d.Category) {
				t.Errorf("%s: diagnostic Category = %q, want %q", root, d.Category, anName)
			}
			if !strings.HasSuffix(d.Message, " ("+anName+")") {
				t.Errorf("%s: diagnostic missing trailing (%s): %s", root, anName, d.Message)
			}
			if !strings.Contains(d.Message, "; hint: ") {
				t.Errorf("%s: diagnostic missing hint: %s", root, d.Message)
			}
		}

		if primaryForPkg[pkgPath] == anName {
			if len(root.Diagnostics) == 0 {
				t.Errorf("%s: expected diagnostics from primary analyzer, got 0", root)
			}
			continue
		}

		if exp := expectedCross[pkgPath][anName]; exp > 0 {
			if crossSeen[pkgPath] == nil {
				crossSeen[pkgPath] = map[string]int{}
			}
			crossSeen[pkgPath][anName] += len(root.Diagnostics)
			continue
		}

		for _, d := range root.Diagnostics {
			pos := root.Package.Fset.Position(d.Pos)
			t.Errorf("%s: unexpected cross-analyzer diagnostic at %s:%d: %s",
				root, filepath.Base(pos.Filename), pos.Line, d.Message)
		}
	}

	for pkg, wantMap := range expectedCross {
		for anName, wantCount := range wantMap {
			if got := crossSeen[pkg][anName]; got != wantCount {
				t.Errorf("%s/%s: cross-analyzer diagnostics = %d, want %d", pkg, anName, got, wantCount)
			}
		}
	}
}
