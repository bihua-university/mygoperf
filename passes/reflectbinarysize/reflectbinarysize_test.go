package reflectbinarysize_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/reflectbinarysize"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), reflectbinarysize.Analyzer, "./mp5/mp5001/...")
}
