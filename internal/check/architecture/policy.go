package architecture

import (
	"fmt"
	"sort"
	"strings"
)

const (
	CodeUnsupported            = "host.arch.unsupported"
	CodeMixedWithoutMultiArch  = "cluster.arch.mixed_without_multiarch"
	CodeServerMismatch         = "cluster.arch.server_mismatch"
	CodeBootstrapRequiresARM64 = "cluster.arch.bootstrap_requires_arm64"
)

// NodeFact is the architecture and effective RKE2 role observed for one node.
type NodeFact struct {
	Name   string
	Arch   string
	Server bool
}

// PolicyError identifies a stable architecture policy failure.
type PolicyError struct {
	Code    string
	Message string
}

func (e *PolicyError) Error() string {
	return e.Message
}

// Normalize converts supported machine architecture names to Go architecture names.
func Normalize(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "x86_64", "amd64":
		return "amd64", nil
	case "aarch64", "arm64":
		return "arm64", nil
	default:
		return "", &PolicyError{
			Code:    CodeUnsupported,
			Message: fmt.Sprintf("Unsupported architecture: %s (only amd64 and arm64 are supported)", strings.TrimSpace(value)),
		}
	}
}

// Validate enforces homogeneous clusters by default and worker-only heterogeneity
// when multiarch installation is explicitly enabled.
func Validate(facts []NodeFact, multiArch bool) error {
	all := make(map[string][]string)
	servers := make(map[string][]string)

	for _, fact := range facts {
		arch, err := Normalize(fact.Arch)
		if err != nil {
			return err
		}
		all[arch] = append(all[arch], fact.Name)
		if fact.Server {
			servers[arch] = append(servers[arch], fact.Name)
		}
	}

	if !multiArch && len(all) > 1 {
		return &PolicyError{
			Code:    CodeMixedWithoutMultiArch,
			Message: "multiple node architectures detected without --multiarch:\n" + formatGroups(all),
		}
	}
	if multiArch && len(servers) > 1 {
		return &PolicyError{
			Code:    CodeServerMismatch,
			Message: "server node architectures must be identical in multiarch mode:\n" + formatGroups(servers) + "\nonly worker-only nodes may use a different architecture",
		}
	}
	return nil
}

// ValidateBootstrap requires the initial server to match the platform selected
// for the Docker compatibility manifest in the multiarch RKE2 archive.
func ValidateBootstrap(name, arch string, multiArch bool) error {
	if !multiArch {
		return nil
	}

	normalized, err := Normalize(arch)
	if err != nil {
		return err
	}
	if normalized != "arm64" {
		return &PolicyError{
			Code: CodeBootstrapRequiresARM64,
			Message: fmt.Sprintf(
				"multiarch installation requires an arm64 bootstrap server; bootstrap node %s is %s",
				name,
				normalized,
			),
		}
	}
	return nil
}

func formatGroups(groups map[string][]string) string {
	arches := make([]string, 0, len(groups))
	for arch := range groups {
		arches = append(arches, arch)
		sort.Strings(groups[arch])
	}
	sort.Strings(arches)

	lines := make([]string, 0, len(arches))
	for _, arch := range arches {
		lines = append(lines, fmt.Sprintf("  %s: [%s]", arch, strings.Join(groups[arch], " ")))
	}
	return strings.Join(lines, "\n")
}
