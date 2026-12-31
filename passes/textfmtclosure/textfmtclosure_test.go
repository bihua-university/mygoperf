package textfmtclosure_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bihua-university/mygoperf/internal/testutil"
	"github.com/bihua-university/mygoperf/passes/textfmtclosure"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, testutil.TestData(t), textfmtclosure.Analyzer, "./mp3/mp3000")
}
