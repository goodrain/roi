package production

import (
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
)

func TestArchitectureConsistencyAllowsMixedWorkerInMultiArchMode(t *testing.T) {
	cluster := architectureTestCluster()
	checker := NewProductionChecker(cluster, nil, noopLogger{}, nil, nil, true).(*ProductionCheckerImpl)
	report := &ProductionCheckReport{HardwareResults: map[string]*HardwareResult{
		"server-1": {Architecture: "x86_64"},
		"worker-1": {Architecture: "aarch64"},
	}}

	if err := checker.checkArchitectureConsistency(report); err != nil {
		t.Fatalf("checkArchitectureConsistency() error = %v", err)
	}
	if !report.ArchConsistent || report.ClusterArchitecture != "mixed" {
		t.Fatalf("report = %#v, want consistent mixed worker architecture", report)
	}
}

func TestArchitectureConsistencyAllowsMixedServersInMultiArchMode(t *testing.T) {
	cluster := architectureTestCluster()
	cluster.RoleGroups.Etcd = []string{"server-1", "worker-1"}
	checker := NewProductionChecker(cluster, nil, noopLogger{}, nil, nil, true).(*ProductionCheckerImpl)
	report := &ProductionCheckReport{HardwareResults: map[string]*HardwareResult{
		"server-1": {Architecture: "amd64"},
		"worker-1": {Architecture: "arm64"},
	}}

	if err := checker.checkArchitectureConsistency(report); err != nil {
		t.Fatalf("checkArchitectureConsistency() error = %v", err)
	}
	if !report.ArchConsistent || report.ClusterArchitecture != "mixed" {
		t.Fatalf("report = %#v, want consistent mixed server architecture", report)
	}
}

func architectureTestCluster() *v1alpha1.Cluster {
	return &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "server-1"},
			{Name: "worker-1"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Master: []string{"server-1"},
			Etcd:   []string{"server-1"},
			Worker: []string{"worker-1"},
		},
	}
}

type noopLogger struct{}

func (noopLogger) Debug(string, ...interface{}) {}
func (noopLogger) Info(string, ...interface{})  {}
func (noopLogger) Warn(string, ...interface{})  {}
func (noopLogger) Error(string, ...interface{}) {}
