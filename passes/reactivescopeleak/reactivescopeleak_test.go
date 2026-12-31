package reactivescopeleak_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/reactivescopeleak"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), reactivescopeleak.Analyzer, "./mp1/mp1001")
}
