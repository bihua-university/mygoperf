package dynamicloop_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/dynamicloop"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), dynamicloop.Analyzer, "./mp3/mp3001")
}
