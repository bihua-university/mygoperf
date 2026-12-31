package rowfanout_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/rowfanout"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), rowfanout.Analyzer, "./mp2/mp2001")
}
