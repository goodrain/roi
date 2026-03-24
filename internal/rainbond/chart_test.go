package rainbond

import "testing"

func TestChartFileNameNormalizesVersion(t *testing.T) {
	got := chartFileName("v6.6.2-release")
	want := "rainbond-6.6.2.tgz"
	if got != want {
		t.Fatalf("chartFileName() = %s, want %s", got, want)
	}
}
