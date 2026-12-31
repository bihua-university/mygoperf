package stylefastpath_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/stylefastpath"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), stylefastpath.Analyzer, "./mp4/mp4002")
}
