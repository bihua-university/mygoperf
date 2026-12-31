package virtualscroll_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/virtualscroll"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), virtualscroll.Analyzer, "./mp2/mp2002")
}
