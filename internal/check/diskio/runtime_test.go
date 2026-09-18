package diskio

import "testing"

func TestCheckHandlesFioRuntimeBoundaryWithoutWeakeningIOThresholds(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		outputs               []string
		calls                 int
		pass, warning, retest bool
		wantErr               bool
	}{
		{name: "exact duration", outputs: []string{fioJSON(2, 1000, 5000)}, calls: 1, pass: true},
		{name: "4998 ms retests and accepts 14998 ms", outputs: []string{fioJSON(2, 1000, 4998), fioJSON(2, 3000, 14998)}, calls: 2, pass: true, retest: true},
		{name: "50 ms tolerance boundary", outputs: []string{fioJSON(2, 1000, 4950), fioJSON(2, 3000, 14950)}, calls: 2, pass: true, retest: true},
		{name: "51 ms short blocks", outputs: []string{fioJSON(2, 1000, 4949)}, calls: 1, wantErr: true},
		{name: "retest too short blocks", outputs: []string{fioJSON(2, 1000, 4998), fioJSON(2, 3000, 14949)}, calls: 2, retest: true, wantErr: true},
		{name: "retest still requires samples", outputs: []string{fioJSON(2, 1000, 4998), fioJSON(2, 99, 14998)}, calls: 2, retest: true, wantErr: true},
		{name: "retest warning retained", outputs: []string{fioJSON(2, 1000, 4998), fioJSON(30, 3000, 14998)}, calls: 2, warning: true, retest: true},
		{name: "retest rejects slow disk", outputs: []string{fioJSON(2, 1000, 4998), fioJSON(51, 3000, 14998)}, calls: 2, retest: true},
		{name: "retest errors never fall back", outputs: []string{fioJSON(2, 1000, 4998), `{}`}, calls: 2, retest: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &fakeConnection{arch: "x86_64", outputs: tc.outputs}
			result, err := Check(conn, EtcdWALPath)
			if (err != nil) != tc.wantErr || result.Pass != tc.pass || result.Warning != tc.warning || result.Retested != tc.retest || conn.measureCalls != tc.calls {
				t.Fatalf("result=%+v, err=%v, calls=%d; want pass=%t warning=%t retest=%t error=%t calls=%d", result, err, conn.measureCalls, tc.pass, tc.warning, tc.retest, tc.wantErr, tc.calls)
			}
			if conn.cleanups != 1 {
				t.Fatalf("temporary fio cleanup calls=%d", conn.cleanups)
			}
		})
	}
}
