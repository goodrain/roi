package diskio

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func fioJSON(p99 float64, samples int, runtimeMS int) string {
	// fio 3.42 reports zero sync.total_ios for fdatasync despite valid samples.
	return fmt.Sprintf(`{"jobs":[{"error":0,"write":{"io_bytes":4096000,"runtime":%d},"sync":{"total_ios":0,"lat_ns":{"N":%d,"percentile":{"99.000000":%g}}}}]}`, runtimeMS, samples, p99*1e6)
}

func TestParseFioUsesSyncLatencySamples(t *testing.T) {
	m, err := parseFio(fioJSON(2.5, 1200, 5001))
	if err != nil {
		t.Fatal(err)
	}
	if m.P99Millis != 2.5 || m.Samples != 1200 || m.RuntimeMillis != 5001 {
		t.Fatalf("measurement = %+v", m)
	}
}

func TestParseFioRejectsIncompleteOrFailedMeasurements(t *testing.T) {
	valid := fioJSON(2.5, 1200, 5001)
	cases := []string{
		``, `{}`, `{"jobs":[]}`, `{"jobs":[{},{}]}`, `not json`,
		strings.Replace(valid, `"error":0`, `"error":5`, 1),
		strings.Replace(valid, `"error":0,`, ``, 1),
		strings.Replace(valid, `"io_bytes":4096000`, `"io_bytes":0`, 1),
		strings.Replace(valid, `"runtime":5001`, `"runtime":0`, 1),
		strings.Replace(valid, `"99.000000":2.5e+06`, `"95.000000":2.5e+06`, 1),
		fioJSON(0, 1000, 5001), fioJSON(-1, 1000, 5001), fioJSON(2, 0, 5001),
	}
	for i, input := range cases {
		if _, err := parseFio(input); err == nil {
			t.Errorf("case %d accepted invalid measurement: %s", i, input)
		}
	}
}

func TestEvaluateProbeFastPassBorderlineRetestAndHardFailure(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		values                         []Measurement
		pass, warning, retest, wantErr bool
	}{
		{"fast", []Measurement{{P99Millis: 2, Samples: 1000}}, true, false, false, false},
		{"warning", []Measurement{{P99Millis: 30, Samples: 500}}, false, true, false, false},
		{"50 ms needs confirmation", []Measurement{{P99Millis: 50, Samples: 500}}, false, true, false, false},
		{"above 50 ms rejects", []Measurement{{P99Millis: 50.01, Samples: 500}}, false, false, false, false},
		{"lower boundary retest", []Measurement{{P99Millis: 16, Samples: 500}, {P99Millis: 15, Samples: 1500}}, true, false, true, false},
		{"20 ms passes", []Measurement{{P99Millis: 20, Samples: 500}, {P99Millis: 20, Samples: 1500}}, true, false, true, false},
		{"upper boundary retest", []Measurement{{P99Millis: 24, Samples: 500}, {P99Millis: 20, Samples: 1500}}, true, false, true, false},
		{"retest warns", []Measurement{{P99Millis: 19, Samples: 500}, {P99Millis: 20.01, Samples: 1500}}, false, true, true, false},
		{"retest rejects", []Measurement{{P99Millis: 21, Samples: 500}, {P99Millis: 51, Samples: 1500}}, false, false, true, false},
		{"few samples retest", []Measurement{{P99Millis: 2, Samples: 50}, {P99Millis: 2, Samples: 100}}, true, false, true, false},
		{"few samples still fails", []Measurement{{P99Millis: 2, Samples: 50}, {P99Millis: 2, Samples: 99}}, false, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			result, err := evaluateProbe(func(seconds int) (Measurement, error) {
				wantSeconds := 5
				if calls > 0 {
					wantSeconds = 15
				}
				if seconds != wantSeconds {
					t.Errorf("duration = %d, want %d", seconds, wantSeconds)
				}
				if calls >= len(tc.values) {
					t.Fatal("unexpected extra probe")
				}
				value := tc.values[calls]
				value.RuntimeMillis = int64(seconds) * 1000
				calls++
				return value, nil
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if result.Pass != tc.pass || result.Warning != tc.warning || result.Retested != tc.retest || calls != len(tc.values) {
				t.Fatalf("result = %+v, calls = %d", result, calls)
			}
		})
	}
}

func TestEvaluateProbeNeverFallsBackToInitialPassAfterRetestError(t *testing.T) {
	calls := 0
	result, err := evaluateProbe(func(int) (Measurement, error) {
		calls++
		if calls == 1 {
			return Measurement{P99Millis: 19, Samples: 1000, RuntimeMillis: 5000}, nil
		}
		return Measurement{}, errors.New("fio timed out")
	})
	if err == nil || result.Pass {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}
