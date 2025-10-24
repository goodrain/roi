package install

import "github.com/rainbond/rainbond-offline-installer/pkg/options"

// Re-export types from options package for backward compatibility
type InstallMode = options.InstallMode
type InstallOptions = options.InstallOptions
type PhaseControl = options.PhaseControl

const (
	ModeSingleNode = options.ModeSingleNode
	ModeProduction = options.ModeProduction
	ModeAuto       = options.ModeAuto
)
