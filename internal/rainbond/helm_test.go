package rainbond

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
	helmtime "helm.sh/helm/v3/pkg/time"
)

func TestPrintReleaseInfoUsesSingleLineSummaryByDefault(t *testing.T) {
	logger.InitForTest()

	rel := &release.Release{
		Name:      "rainbond",
		Namespace: "rbd-system",
		Version:   3,
		Chart: &chart.Chart{
			Metadata: &chart.Metadata{
				Name:    "rainbond",
				Version: "6.10.0",
			},
		},
		Info: &release.Info{
			Status:       release.StatusDeployed,
			LastDeployed: helmtime.Time{Time: time.Unix(1700000000, 0)},
		},
	}

	output := captureLoggerOutput(t, func() {
		printReleaseInfo(rel)
	})

	if strings.Contains(output, "Helm Release Info") {
		t.Fatalf("printReleaseInfo() output = %q, want concise summary without legacy block header", output)
	}
	if strings.Contains(output, "Last Deployed:") {
		t.Fatalf("printReleaseInfo() output = %q, want no verbose last deployed line at info level", output)
	}
	if !strings.Contains(output, "Helm release deployed: rainbond") {
		t.Fatalf("printReleaseInfo() output = %q, want concise summary", output)
	}
}

func captureLoggerOutput(t *testing.T, fn func()) string {
	t.Helper()

	var buf bytes.Buffer
	oldOutput := logger.Log.Out
	logger.Log.SetOutput(&buf)
	defer logger.Log.SetOutput(oldOutput)

	fn()

	return buf.String()
}
