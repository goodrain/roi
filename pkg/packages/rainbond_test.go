package packages

import "testing"

func TestGetRainbondPackagesKeepsFullChartVersionInURL(t *testing.T) {
	pkgs := GetRainbondPackages("v6.6.2-release", "amd64")

	var chartPkg *Package
	for i := range pkgs {
		if pkgs[i].Name == "rainbond.tgz" {
			chartPkg = &pkgs[i]
			break
		}
	}

	if chartPkg == nil {
		t.Fatal("rainbond chart package not found")
	}

	want := "https://chart.rainbond.com/charts/rainbond-v6.6.2-release.tgz"
	if len(chartPkg.URLs) != 1 || chartPkg.URLs[0] != want {
		t.Fatalf("chart URL = %v, want [%s]", chartPkg.URLs, want)
	}
}
