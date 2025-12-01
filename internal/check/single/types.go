package single

// BasicCheckResult represents the result of basic checks for single-node installation
type BasicCheckResult struct {
	NodeName      string
	Pass          bool
	Architecture  string
	CPUCores      int
	MemoryGB      int
	DiskSpaceGB   int
	OSVersion     string
	KernelVersion string
	DNSConfigured bool
	DNSServers    string
	Warnings      []string
	Errors        []string
}

// Logger defines logging interface
type Logger interface {
	Debug(format string, v ...interface{})
	Info(format string, v ...interface{})
	Warn(format string, v ...interface{})
	Error(format string, v ...interface{})
}

// SSHExecutor defines SSH command execution interface
type SSHExecutor interface {
	ExecuteCommand(cmd string) (string, error)
}

// BasicChecker defines the interface for single-node basic checks
type BasicChecker interface {
	Check() (*BasicCheckResult, error)
}
