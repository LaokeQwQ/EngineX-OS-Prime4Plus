package analyzer

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Row 644 of docs/REGRESSION-CHECKLIST.md names the command that runs its tests. Every test this lane added
// for it must match that -run pattern, or the row passes without running them (review of r4: P3-4).
func TestAnalyzerChecklistRowRunsItsTests(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "REGRESSION-CHECKLIST.md"))
	if err != nil {
		t.Skip("no checklist next to the package")
	}
	var row string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "Analysis engine choice (Engine is the default, BeatGridX opt-in)") {
			row = line
			break
		}
	}
	if row == "" {
		t.Fatal("the analysis-engine row is not in the checklist")
	}
	m := regexp.MustCompile(`-run '([^']*)'`).FindStringSubmatch(row)
	if m == nil {
		t.Fatal("the row has no go test -run pattern")
	}
	re, err := regexp.Compile(strings.ReplaceAll(m[1], `\|`, "|"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"TestEngineAddedRowsWithZeroPdbImportKeyAreAnalyzedAndRekordboxRowsAreNot",
		"TestFolderAndPlaylistAnalyzeTreatPdbImportKeyZeroAsAnEngineRow",
		"TestConsoleAnalyzeNamesTheFormatsAndKeepsTitleAndIDApart",
		"TestBeatGridXFallbackToDSPDecodesHelperFormats",
		"TestPlaylistTracksTitleFoldsUnicodeCase",
		"TestPlaylistAnalyzeBlankPlaylistIsABadRequest",
		"TestAnalyzerSocketServesRowsEngineAddedWithZeroPdbImportKey",
		"TestOverviewFollowsEngineModel",
		"TestOverviewStreamMatchesBatch",
		"TestPerformanceBlobsRawBandPeaksAreFloat32Exact",
		"TestOverviewProgressPublishesEachBinOnce",
		"TestOverviewProgressTwentyMinutes",
		"TestOverviewProgressBinsEqualFinal",
		"TestOverviewCompactionConservesEnergy",
		"TestExplicitAnalyzeWithEngineSelectedIgnoresTheStreamRequest",
		"TestKeyAccuracyFloor",
	} {
		if !re.MatchString(name) {
			t.Errorf("the checklist -run pattern misses %s", name)
		}
	}
	if !strings.Contains(row, "a positive `pdbImportKey`") || strings.Contains(row, "a rekordbox `pdbImportKey`") {
		t.Error("the row must say a positive `pdbImportKey` marks a rekordbox row (Engine writes 0 on its own rows)")
	}
}
