package preflight

import (
	"errors"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/check/diskio"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func TestDiskIOValidatorReportsAllEtcdNodesInOrderConcurrently(t *testing.T) {
	logger.InitForTest()
	cluster := &v1alpha1.Cluster{
		Hosts:      []v1alpha1.HostConfig{{Name: "fast"}, {Name: "slow"}, {Name: "broken"}, {Name: "worker"}},
		RoleGroups: v1alpha1.RoleGroups{Etcd: []string{"fast", "slow", "broken"}, Worker: []string{"worker"}},
	}
	fast, slow, broken := &fakeSSHConnection{}, &fakeSSHConnection{}, &fakeSSHConnection{}
	v := NewDiskIOValidator(cluster, &fakeSSHManager{connections: map[string]*fakeSSHConnection{"fast": fast, "slow": slow, "broken": broken}})
	started, release := make(chan struct{}, 3), make(chan struct{})
	v.check = func(conn scope.SSHConnection, target string) (diskio.Result, error) {
		started <- struct{}{}
		<-release
		if target != diskio.EtcdWALPath {
			return diskio.Result{}, errors.New("wrong test target")
		}
		if conn == broken {
			return diskio.Result{}, errors.New("timeout")
		}
		p99 := 60.0
		if conn == fast {
			p99 = 2
		}
		return diskio.Result{Pass: conn == fast, Path: target, TestDirectory: "/data", Measurement: diskio.Measurement{P99Millis: p99, Samples: 1000}}, nil
	}
	report := NewReport()
	done := make(chan error, 1)
	go func() { done <- v.Validate(report) }()
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("etcd probes did not run concurrently")
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(report.Infos) != 1 || len(report.Blockers) != 2 {
		t.Fatalf("report=%+v", report)
	}
	if report.Blockers[0].Host != "slow" || report.Blockers[1].Host != "broken" {
		t.Fatalf("blockers not in host order: %+v", report.Blockers)
	}
	if !report.HasHardBlockers() {
		t.Fatal("IO failures must be hard blockers")
	}
}

func TestDiskIOValidatorSkipsWorkersAndExistingHardBlockers(t *testing.T) {
	cluster := validPreflightCluster()
	cluster.RoleGroups.Etcd = nil
	if err := NewDiskIOValidator(cluster, nil).Validate(NewReport()); err != nil {
		t.Fatal(err)
	}
	cluster.RoleGroups.Etcd = []string{"node1"}
	report := NewReport()
	report.AddBlocker("config.invalid", "node1", "invalid")
	if err := NewDiskIOValidator(cluster, nil).Validate(report); err != nil {
		t.Fatal(err)
	}
	if len(report.Blockers) != 1 {
		t.Fatalf("report=%+v", report)
	}
}

func TestDiskIOFailureStopsPrepareBeforeRemediation(t *testing.T) {
	logger.InitForTest()
	cluster := validPreflightCluster()
	v := NewDiskIOValidator(cluster, &fakeSSHManager{connectErrs: map[string]error{"node1": errors.New("offline")}})
	order := []string{}
	runner := &Runner{validators: []Validator{v}, remediators: []Remediator{fakeRemediator{name: "must-not-run", order: &order}}}
	report, err := runner.Run()
	if err == nil || !report.HasHardBlockers() || len(order) != 0 {
		t.Fatalf("report=%+v, err=%v, order=%v", report, err, order)
	}
}

// Remediation tests isolate system settings while retaining the IO validator.
func withHealthyDiskIO(t *testing.T, runner *Runner) *Runner {
	t.Helper()
	for _, validator := range runner.validators {
		if v, ok := validator.(*DiskIOValidator); ok {
			v.check = func(scope.SSHConnection, string) (diskio.Result, error) {
				return diskio.Result{Pass: true, Measurement: diskio.Measurement{P99Millis: 1, Samples: 1000}}, nil
			}
			return runner
		}
	}
	t.Fatal("missing IO validator")
	return nil
}

func TestNewRunnerRegistersMandatoryDiskIOValidation(t *testing.T) {
	runner := NewRunner(&scope.ClusterScope{Cluster: validPreflightCluster()})
	for _, v := range runner.validators {
		if _, ok := v.(*DiskIOValidator); ok {
			return
		}
	}
	t.Fatal("default prepare runner is missing mandatory IO validation")
}
