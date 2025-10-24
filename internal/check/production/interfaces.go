package production

// Logger defines the logging interface
type Logger interface {
	Debug(format string, v ...interface{})
	Info(format string, v ...interface{})
	Warn(format string, v ...interface{})
	Error(format string, v ...interface{})
}

// StepProgress defines the progress reporting interface
type StepProgress interface {
	UpdateSubStep(message string)
	StartNodeProcessing(nodeIP string)
	CompleteNodeStep(nodeIP string)
}

// SSHExecutor defines the interface for executing commands on remote hosts
type SSHExecutor interface {
	ExecuteCommand(cmd string) (string, error)
	CopyFile(localPath, remotePath string) error
	CopyFileFrom(remotePath, localPath string) error
}

// NodeInfo represents basic node information
type NodeInfo struct {
	Name            string
	Address         string
	InternalAddress string
	User            string
}

// HardwareChecker checks hardware resources on a node
type HardwareChecker interface {
	Check() (*HardwareResult, error)
}

// DiskIOChecker checks disk IO performance
type DiskIOChecker interface {
	Check(device string) (*DiskIOResult, error)
}

// NetworkChecker checks network quality between nodes
type NetworkChecker interface {
	CheckPairNetwork(source, target *NodeInfo) (*NetworkResult, error)
	CheckClusterNetwork(nodes []*NodeInfo) ([]NetworkResult, error)
}

// ProductionChecker is the main interface for production environment checks
type ProductionChecker interface {
	RunChecks() (*ProductionCheckReport, error)
	SaveReport(report *ProductionCheckReport, path string) error
}
