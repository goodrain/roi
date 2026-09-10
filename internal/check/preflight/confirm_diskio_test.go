package preflight

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/internal/check/diskio"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestDiskIOWarningCannotBeAcceptedByPipedYes(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = reader
	t.Cleanup(func() { os.Stdin = original; reader.Close() })
	if _, err := writer.WriteString("yes\n"); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	if err := confirmDiskIOWarnings([]Finding{{Host: "node1", Message: "P99 30 ms"}}); err == nil {
		t.Fatal("non-interactive yes bypassed manual confirmation")
	}
}

func TestDiskIOWarningPromptRequiresExplicitInteractiveConsent(t *testing.T) {
	warnings := []Finding{{Host: "node1", Message: "sync P99 30 ms"}, {Host: "node2", Message: "sync P99 45 ms"}}
	for _, tc := range []struct {
		name, answer       string
		terminal, accepted bool
	}{
		{"yes", "yes\n", true, true}, {"short yes", "y\n", true, true}, {"uppercase", "YES\n", true, true},
		{"no", "n\n", true, false}, {"default no", "\n", true, false}, {"EOF", "", true, false},
		{"incomplete answer", "yes", true, false}, {"invalid answer", "continue\n", true, false},
		{"piped yes", "yes\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			err := promptDiskIOWarnings(warnings, strings.NewReader(tc.answer), &output, tc.terminal)
			if (err == nil) != tc.accepted {
				t.Fatalf("err=%v, accepted=%v", err, tc.accepted)
			}
			if tc.terminal && (!strings.Contains(output.String(), "node1") || !strings.Contains(output.String(), "node2")) {
				t.Fatalf("missing affected nodes: %s", output.String())
			}
		})
	}
}

func TestDiskIOWarningsAreConfirmedTogetherBeforeRemediation(t *testing.T) {
	logger.InitForTest()
	for _, accept := range []bool{false, true} {
		cluster := &v1alpha1.Cluster{Hosts: []v1alpha1.HostConfig{{Name: "a"}, {Name: "b"}}, RoleGroups: v1alpha1.RoleGroups{Etcd: []string{"a", "b"}}}
		v := NewDiskIOValidator(cluster, &fakeSSHManager{connections: map[string]*fakeSSHConnection{"a": {}, "b": {}}})
		v.check = func(scope.SSHConnection, string) (diskio.Result, error) {
			return diskio.Result{Warning: true, Path: diskio.EtcdWALPath, TestDirectory: "/data", Measurement: diskio.Measurement{P99Millis: 30, Samples: 500}}, nil
		}
		calls := 0
		v.confirm = func(warnings []Finding) error {
			calls++
			if len(warnings) != 2 {
				t.Errorf("warning count=%d", len(warnings))
			}
			if !accept {
				return errors.New("not confirmed")
			}
			return nil
		}
		order := []string{}
		runner := &Runner{validators: []Validator{v}, remediators: []Remediator{fakeRemediator{name: "change-host", order: &order}}}
		report, err := runner.Run()
		if calls != 1 || len(report.Warnings) != 2 || (err == nil) != accept || (len(order) > 0) != accept {
			t.Fatalf("accept=%v calls=%d report=%+v err=%v order=%v", accept, calls, report, err, order)
		}
	}
}

func TestDiskIOHardFailureNeverOffersWarningOverride(t *testing.T) {
	logger.InitForTest()
	cluster := &v1alpha1.Cluster{Hosts: []v1alpha1.HostConfig{{Name: "warning"}, {Name: "blocked"}}, RoleGroups: v1alpha1.RoleGroups{Etcd: []string{"warning", "blocked"}}}
	warnConn, blockConn := &fakeSSHConnection{}, &fakeSSHConnection{}
	for _, inspectionError := range []bool{false, true} {
		v := NewDiskIOValidator(cluster, &fakeSSHManager{connections: map[string]*fakeSSHConnection{"warning": warnConn, "blocked": blockConn}})
		v.check = func(conn scope.SSHConnection, _ string) (diskio.Result, error) {
			if conn == warnConn {
				return diskio.Result{Warning: true, Measurement: diskio.Measurement{P99Millis: 30, Samples: 500}}, nil
			}
			if inspectionError {
				return diskio.Result{}, errors.New("fio failed")
			}
			return diskio.Result{Measurement: diskio.Measurement{P99Millis: 60, Samples: 500}}, nil
		}
		v.confirm = func([]Finding) error { t.Error("confirmation offered despite hard failure"); return nil }
		report := NewReport()
		if err := v.Validate(report); err != nil {
			t.Fatal(err)
		}
		if !report.HasHardBlockers() || len(report.Warnings) != 1 {
			t.Fatalf("report=%+v", report)
		}
	}
}
