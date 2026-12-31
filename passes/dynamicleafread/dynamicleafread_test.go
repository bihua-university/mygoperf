package dynamicleafread_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/dynamicleafread"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), dynamicleafread.Analyzer, "./mp3/mp3002")
}
