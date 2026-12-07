package lsp

import "time"

// SetAnalysisDebounceForTest changes how long servers created afterwards wait after an
// edit before analyzing, and returns a restore function.
func SetAnalysisDebounceForTest(d time.Duration) func() {
	prev := analysisDebounce
	analysisDebounce = d
	return func() { analysisDebounce = prev }
}
