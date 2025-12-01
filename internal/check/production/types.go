package production

import (
	"time"
)

// CheckResult represents the result of a production check
type CheckResult struct {
	Pass    bool
	Message string
	Details interface{}
}

// HardwareResult represents hardware check result for a single node
type HardwareResult struct {
	NodeName       string
	Architecture   string // System architecture (amd64 or arm64)
	CPUCores       int
	CPUModel       string
	MemoryGB       int
	DiskSpaceGB    int
	OSVersion      string
	KernelVersion  string
	SystemdVersion string
	SELinuxStatus  string
	FirewallStatus string
	TimeSync       bool
	DNSConfigured  bool   // Whether /etc/resolv.conf has valid DNS servers
	DNSServers     string // DNS servers configured
	Pass           bool
	Warnings       []string
	Errors         []string
}

// DiskIOResult represents disk IO performance check result
type DiskIOResult struct {
	NodeName      string
	Device        string
	ReadMBps      float64 // Sequential read speed (MB/s)
	WriteMBps     float64 // Sequential write speed (MB/s)
	ReadIOPS      int     // Random read IOPS
	WriteIOPS     int     // Random write IOPS
	Latency       float64 // Average latency (ms)
	Pass          bool
	Message       string
	TestDuration  time.Duration
}

// NetworkResult represents network quality check result between two nodes
type NetworkResult struct {
	SourceNode string
	TargetNode string
	Latency    float64 // Average latency (ms)
	Bandwidth  float64 // Bandwidth (Mbps)
	PacketLoss float64 // Packet loss percentage
	Pass       bool
	Message    string
}

// ProductionCheckReport represents the complete production check report
type ProductionCheckReport struct {
	OverallPass        bool
	ClusterArchitecture string                          // Cluster architecture (amd64 or arm64)
	ArchConsistent     bool                            // Whether all nodes have consistent architecture
	StartTime          time.Time
	EndTime            time.Time
	Duration           time.Duration
	HardwareResults    map[string]*HardwareResult  // key: node name
	DiskIOResults      map[string]*DiskIOResult    // key: "nodeName:device"
	NetworkResults     []NetworkResult
	Summary            string
}

// CheckThresholds defines the minimum requirements for production environment
type CheckThresholds struct {
	// Hardware thresholds
	MinCPUCores  int
	MinMemoryGB  int
	MinDiskGB    int

	// Disk IO thresholds
	MinReadMBps   float64
	MinWriteMBps  float64
	MinReadIOPS   int
	MinWriteIOPS  int
	MaxLatency    float64

	// Network thresholds
	MaxNetworkLatency float64
	MinBandwidthMbps  float64
	MaxPacketLoss     float64
}

// DefaultProductionThresholds returns the default thresholds for production environment
func DefaultProductionThresholds() *CheckThresholds {
	return &CheckThresholds{
		// Hardware requirements
		MinCPUCores:  4,
		MinMemoryGB:  8,
		MinDiskGB:    100,

		// Disk IO requirements (based on SSD standards)
		MinReadMBps:   100,  // 100 MB/s sequential read
		MinWriteMBps:  50,   // 50 MB/s sequential write
		MinReadIOPS:   500,  // 500 IOPS random read
		MinWriteIOPS:  300,  // 300 IOPS random write
		MaxLatency:    20,   // 20ms average latency

		// Network requirements
		MaxNetworkLatency: 10,   // 10ms
		MinBandwidthMbps:  100,  // 100 Mbps
		MaxPacketLoss:     1.0,  // 1% packet loss
	}
}

// DevelopmentThresholds returns relaxed thresholds for development/testing
func DevelopmentThresholds() *CheckThresholds {
	return &CheckThresholds{
		MinCPUCores:  2,
		MinMemoryGB:  4,
		MinDiskGB:    50,

		MinReadMBps:   50,
		MinWriteMBps:  25,
		MinReadIOPS:   200,
		MinWriteIOPS:  100,
		MaxLatency:    50,

		MaxNetworkLatency: 50,
		MinBandwidthMbps:  10,
		MaxPacketLoss:     5.0,
	}
}
