package options

// InstallMode represents the installation mode
type InstallMode string

const (
	// ModeSingleNode is the single-node all-in-one mode
	ModeSingleNode InstallMode = "single"

	// ModeProduction is the production multi-node mode
	ModeProduction InstallMode = "production"

	// ModeAuto auto-detects the mode based on configuration
	ModeAuto InstallMode = "auto"
)

// InstallOptions contains installation options
type InstallOptions struct {
	// Installation mode
	Mode InstallMode

	// Package mode for installation assets (online/offline)
	PackageMode string

	// Enable heterogeneous node architecture installation.
	MultiArch bool

	// Path to the configuration file
	ConfigPath string

	// Skip production environment checks
	SkipProductionCheck bool

	// Skip system optimization
	SkipSystemOptimization bool

	// Dry run mode (preview only, no actual changes)
	DryRun bool

	// Verbose output
	Verbose bool

	// Phase control
	PhaseControl *PhaseControl
}

// PhaseControl controls which installation phases to execute
type PhaseControl struct {
	// Phases to enable (if empty, all phases are enabled)
	Enabled []string

	// Phases to disable
	Disabled []string

	// ExplicitPrepare is true when the user explicitly requested "roi up --prepare".
	ExplicitPrepare bool
}
