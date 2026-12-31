package coarsestoreread_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/coarsestoreread"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), coarsestoreread.Analyzer, "./mp1/mp1003")
}
