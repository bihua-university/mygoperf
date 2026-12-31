package hotstylealloc_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/hotstylealloc"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), hotstylealloc.Analyzer, "./mp4/mp4001")
}
