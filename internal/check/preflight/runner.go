package preflight

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// Validator adds findings without changing persistent host configuration.
// Performance probes may create and remove private temporary files.
type Validator interface {
	Name() string
	Validate(report *Report) error
}

// Remediator applies supported automatic fixes.
type Remediator interface {
	Name() string
	Remediate(report *Report) error
}

// Verifier checks that remediated items are actually fixed.
type Verifier interface {
	Name() string
	Verify(report *Report) error
}

// Runner executes prepare stages in order.
type Runner struct {
	clusterScope *scope.ClusterScope
	validators   []Validator
	remediators  []Remediator
	verifiers    []Verifier
}

// NewRunner creates a prepare runner with the default validation set.
func NewRunner(clusterScope *scope.ClusterScope) *Runner {
	runner := &Runner{
		clusterScope: clusterScope,
		validators:   make([]Validator, 0),
		remediators:  make([]Remediator, 0),
		verifiers:    make([]Verifier, 0),
	}

	if clusterScope != nil && clusterScope.Cluster != nil {
		multiArch := clusterScope.Options != nil && clusterScope.Options.MultiArch
		var phaseControl *options.PhaseControl
		if clusterScope.Options != nil {
			phaseControl = clusterScope.Options.PhaseControl
		}
		manageAppArmor := optimize.ShouldManageAppArmorForPhaseControl(phaseControl)

		runner.validators = append(runner.validators, NewConfigValidator(clusterScope.Cluster))
		runner.validators = append(runner.validators, NewHostValidator(clusterScope.Cluster, clusterScope.SSHManager, multiArch))
		runner.validators = append(runner.validators, NewResourceValidator(clusterScope.Cluster, clusterScope.SSHManager))
		runner.validators = append(runner.validators, NewStorageValidator(clusterScope.Cluster, clusterScope.SSHManager))
		runner.validators = append(runner.validators, NewSystemSettingsValidator(clusterScope.Cluster, clusterScope.SSHManager).WithManageAppArmor(manageAppArmor))
		runner.validators = append(runner.validators, NewDiskIOValidator(clusterScope.Cluster, clusterScope.SSHManager))
		runner.remediators = append(runner.remediators, NewSafeOptimizeRemediator(clusterScope.Cluster, clusterScope.SSHManager).WithManageAppArmor(manageAppArmor))
		runner.verifiers = append(runner.verifiers, NewPrepareVerifier(clusterScope.Cluster, clusterScope.SSHManager).WithManageAppArmor(manageAppArmor))
	}

	return runner
}

// Validate executes all registered validators.
func (r *Runner) Validate(report *Report) error {
	for _, validator := range r.validators {
		if err := validator.Validate(report); err != nil {
			return fmt.Errorf("%s validation failed: %w", validator.Name(), err)
		}
	}
	return nil
}

// Remediate executes all registered remediators.
func (r *Runner) Remediate(report *Report) error {
	for _, remediator := range r.remediators {
		if err := remediator.Remediate(report); err != nil {
			return fmt.Errorf("%s remediation failed: %w", remediator.Name(), err)
		}
	}
	return nil
}

// Verify executes all registered verifiers.
func (r *Runner) Verify(report *Report) error {
	for _, verifier := range r.verifiers {
		if err := verifier.Verify(report); err != nil {
			return fmt.Errorf("%s verification failed: %w", verifier.Name(), err)
		}
	}
	return nil
}

// Run executes validate, remediate, and verify in order.
func (r *Runner) Run() (*Report, error) {
	report := NewReport()

	if err := r.Validate(report); err != nil {
		return report, err
	}
	if report.HasHardBlockers() {
		return report, fmt.Errorf("prepare validation found blocking issues: %s", SummarizeBlockingIssues(report))
	}

	if err := r.Remediate(report); err != nil {
		return report, err
	}
	if err := r.Verify(report); err != nil {
		return report, err
	}
	if report.HasBlockers() {
		return report, fmt.Errorf("prepare did not resolve all blocking issues: %s", SummarizeBlockingIssues(report))
	}

	return report, nil
}
