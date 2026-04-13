package rainbond

import "testing"

func TestChartFileNameNormalizesVersion(t *testing.T) {
	got := chartFileName("v6.7.0-release")
	want := "rainbond-6.7.0.tgz"
	if got != want {
		t.Fatalf("chartFileName() = %s, want %s", got, want)
	}
}
6.7.16.7.16.7.16.7.16.7.1