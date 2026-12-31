package loopstoreupdate_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/loopstoreupdate"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), loopstoreupdate.Analyzer, "./mp1/mp1002")
}
