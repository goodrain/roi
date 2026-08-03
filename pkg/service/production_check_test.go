package service

import (
	"strings"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/check/production"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

type staticProductionChecker struct {
	report *production.ProductionCheckReport
}

func (c staticProductionChecker) RunChecks() (*production.ProductionCheckReport, error) {
	return c.report, nil
}

func TestProductionCheckServicePropagatesMultiArch(t *testing.T) {
	logger.InitForTest()

	original := newProductionCheckerStep
	defer func() { newProductionCheckerStep = original }()

	var gotMultiArch bool
	newProductionCheckerStep = func(
		cluster *v1alpha1.Cluster,
		executors map[string]production.SSHExecutor,
		logger production.Logger,
		progress production.StepProgress,
		thresholds *production.CheckThresholds,
		multiArch ...bool,
	) production.ProductionChecker {
		gotMultiArch = len(multiArch) > 0 && multiArch[0]
		return staticProductionChecker{report: &production.ProductionCheckReport{
			OverallPass:     true,
			HardwareResults: map[string]*production.HardwareResult{},
			DiskIOResults:   map[string]*production.DiskIOResult{},
		}}
	}

	service := &ProductionCheckServiceImpl{clusterScope: &scope.ClusterScope{
		Cluster: &v1alpha1.Cluster{},
		Options: &options.InstallOptions{MultiArch: true},
	}}
	if err := service.RunProductionChecks(); err != nil {
		t.Fatalf("RunProductionChecks() error = %v", err)
	}
	if !gotMultiArch {
		t.Fatal("production checker did not receive MultiArch=true")
	}
}

func TestRenderProductionReportLines(t *testing.T) {
	t.Parallel()

	report := &production.ProductionCheckReport{
		Duration: 2 * time.Minute,
		HardwareResults: map[string]*production.HardwareResult{
			"master1": {
				NodeName:    "master1",
				CPUCores:    4,
				MemoryGB:    8,
				DiskSpaceGB: 100,
				Pass:        false,
				Warnings:    []string{"Time synchronization is not enabled"},
				Errors:      []string{"Insufficient disk space"},
			},
		},
		DiskIOResults: map[string]*production.DiskIOResult{
			"master1:vda": {
				NodeName:  "master1",
				Device:    "vda",
				ReadMBps:  120,
				WriteMBps: 60,
				ReadIOPS:  600,
				WriteIOPS: 400,
				Pass:      true,
				Message:   "meets baseline",
			},
		},
		NetworkResults: []production.NetworkResult{
			{
				SourceNode: "master1",
				TargetNode: "worker1",
				Latency:    1.2,
				Bandwidth:  900,
				PacketLoss: 0,
				Pass:       false,
				Message:    "packet loss detected",
			},
		},
	}

	lines := renderProductionReportLines(report)
	joined := strings.Join(flattenCheckLogLines(lines), "\n")

	for _, want := range []string{
		"message: [production] Hardware checks",
		"message: [master1] hardware: 4 cores, 8GB RAM, 100GB disk",
		"warning: [master1] Time synchronization is not enabled",
		"error: [master1] Insufficient disk space",
		"message: [production] Disk I/O checks",
		"message: [master1:vda] read 120 MB/s, write 60 MB/s, 600/400 IOPS",
		"message: [production] Network checks",
		"error: [master1→worker1] packet loss detected",
		"message: [production] Duration: 2m0s",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("got lines=%q, want substring %q", joined, want)
		}
	}
}
