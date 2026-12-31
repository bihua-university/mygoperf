package mygoperf

import (
	"golang.org/x/tools/go/analysis"

	"github.com/bihua-university/mygoperf/passes/coarsestoreread"
	"github.com/bihua-university/mygoperf/passes/collectiontypes"
	"github.com/bihua-university/mygoperf/passes/dynamicleafread"
	"github.com/bihua-university/mygoperf/passes/dynamicloop"
	"github.com/bihua-university/mygoperf/passes/dynamicstaticstyle"
	"github.com/bihua-university/mygoperf/passes/forstoreupdate"
	"github.com/bihua-university/mygoperf/passes/hotresourcealloc"
	"github.com/bihua-university/mygoperf/passes/hotstylealloc"
	"github.com/bihua-university/mygoperf/passes/loopstoreupdate"
	"github.com/bihua-university/mygoperf/passes/reactivescopeleak"
	"github.com/bihua-university/mygoperf/passes/reflectbinarysize"
	"github.com/bihua-university/mygoperf/passes/rowfanout"
	"github.com/bihua-university/mygoperf/passes/stylefastpath"
	"github.com/bihua-university/mygoperf/passes/textfmtclosure"
	"github.com/bihua-university/mygoperf/passes/virtualscroll"
)

// Individual analyzers exported by Staticcheck-style check ID.
var (
	// MP1 — Store and reactive state
	MP1000 = forstoreupdate.Analyzer
	MP1001 = reactivescopeleak.Analyzer
	MP1002 = loopstoreupdate.Analyzer
	MP1003 = coarsestoreread.Analyzer

	// MP2 — Collections and virtualization
	MP2000 = collectiontypes.Analyzer
	MP2001 = rowfanout.Analyzer
	MP2002 = virtualscroll.Analyzer

	// MP3 — Dynamic subtrees and text
	MP3000 = textfmtclosure.Analyzer
	MP3001 = dynamicloop.Analyzer
	MP3002 = dynamicleafread.Analyzer

	// MP4 — Style and animation fast paths
	MP4000 = dynamicstaticstyle.Analyzer
	MP4001 = hotstylealloc.Analyzer
	MP4002 = stylefastpath.Analyzer

	// MP5 — Resources, painting, and binary size
	MP5000 = hotresourcealloc.Analyzer
	MP5001 = reflectbinarysize.Analyzer
)

// Category slices grouping analyzers by Staticcheck-style prefix category.
var (
	MP1 = []*analysis.Analyzer{MP1000, MP1001, MP1002, MP1003}
	MP2 = []*analysis.Analyzer{MP2000, MP2001, MP2002}
	MP3 = []*analysis.Analyzer{MP3000, MP3001, MP3002}
	MP4 = []*analysis.Analyzer{MP4000, MP4001, MP4002}
	MP5 = []*analysis.Analyzer{MP5000, MP5001}
)

// Suite lists every MyGo performance analyzer (MP1000–MP5001) in canonical ID
// order, modeled after golang.org/x/tools/go/analysis/passes/modernize.Suite.
var Suite = []*analysis.Analyzer{
	MP1000,
	MP1001,
	MP1002,
	MP1003,
	MP2000,
	MP2001,
	MP2002,
	MP3000,
	MP3001,
	MP3002,
	MP4000,
	MP4001,
	MP4002,
	MP5000,
	MP5001,
}

// ByCode maps each check ID ("MP1000".."MP5001") to its analyzer.
var ByCode = map[string]*analysis.Analyzer{
	forstoreupdate.Code:     MP1000,
	reactivescopeleak.Code:  MP1001,
	loopstoreupdate.Code:    MP1002,
	coarsestoreread.Code:    MP1003,
	collectiontypes.Code:    MP2000,
	rowfanout.Code:          MP2001,
	virtualscroll.Code:      MP2002,
	textfmtclosure.Code:     MP3000,
	dynamicloop.Code:        MP3001,
	dynamicleafread.Code:    MP3002,
	dynamicstaticstyle.Code: MP4000,
	hotstylealloc.Code:      MP4001,
	stylefastpath.Code:      MP4002,
	hotresourcealloc.Code:   MP5000,
	reflectbinarysize.Code:  MP5001,
}
