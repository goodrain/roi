package service

import (
	"strings"
	"testing"
	"time"

	"github.com/rainbond/rainbond-offline-installer/internal/check/production"
)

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
