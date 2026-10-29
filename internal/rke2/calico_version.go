package rke2

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/check/architecture"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/packages"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"gopkg.in/yaml.v3"
)

const (
	calicoDefaultVersion     = "v3.28.1"
	calicoLegacyVersion      = "v3.26.3"
	calicoServerStateCommand = "if [ -d /var/lib/rancher/rke2/server/db ] || [ -f /etc/rancher/rke2/rke2.yaml ]; then echo existing; else echo new; fi"
	calicoStateCommand       = "if [ -f " + RKE2CalicoConfigFile + " ]; then cat " + RKE2CalicoConfigFile + "; else " + calicoServerStateCommand + "; fi"
)

type calicoCommandRunner interface {
	RunCommand(string) (string, string, error)
}

// ResolveCalicoVersion selects a single version before installing any node.
// Saved selections are retained on retries and expansion, never downgraded.
func ResolveCalicoVersion(cluster *v1alpha1.Cluster, manager scope.SSHManager, existingOnly bool) error {
	version, err := resolveCalicoVersion(cluster, func(host *v1alpha1.HostConfig) (calicoCommandRunner, error) {
		return manager.Connect(host)
	}, existingOnly)
	if err != nil {
		return fmt.Errorf("resolve cluster Calico version: %w", err)
	}
	cluster.Kubernetes.ResolvedCalicoVersion = version
	if version != "" {
		logger.Log.Infof("Cluster Calico version: %s", version)
	}
	return nil
}

func resolveCalicoVersion(cluster *v1alpha1.Cluster, connect func(*v1alpha1.HostConfig) (calicoCommandRunner, error), existingOnly bool) (string, error) {
	if !packages.CNIRequiresCalicoImages(cluster.Kubernetes.CNI) {
		return "", nil
	}
	first := cluster.GetFirstServer()
	if first == nil {
		return "", fmt.Errorf("no bootstrap server for Calico selection")
	}
	conn, err := connect(first)
	if err != nil {
		return "", fmt.Errorf("inspect bootstrap server %s: %w", first.Name, err)
	}
	state, err := readCalicoState(conn)
	if err != nil {
		return "", fmt.Errorf("read Calico configuration on %s: %w", first.Name, err)
	}
	state = strings.TrimSpace(state)
	if state != "new" && state != "existing" && state != calicoDefaultVersion && state != calicoLegacyVersion {
		return "", fmt.Errorf("unrecognized Calico selection %q on %s", state, first.Name)
	}
	if existingOnly && state == "new" {
		return "", fmt.Errorf("existing cluster has no Calico selection or server state")
	}

	hasHygon := false
	for n := range cluster.Hosts {
		host := &cluster.Hosts[n]
		if !cluster.HasRole(host.Name, "master") && !cluster.HasRole(host.Name, "etcd") && !cluster.HasRole(host.Name, "worker") {
			continue
		}
		nodeConn, err := connect(host)
		if err != nil {
			return "", fmt.Errorf("inspect CPU on %s: %w", host.Name, err)
		}
		hygon, err := isHygonNode(nodeConn)
		if err != nil {
			return "", fmt.Errorf("inspect CPU on %s: %w", host.Name, err)
		}
		hasHygon = hasHygon || hygon
	}
	if state == "existing" {
		// Older address-only configs do not identify the version. Read the
		// installed version rather than recomputing it from newly added nodes.
		out, stderr, err := conn.RunCommand(RKE2KubectlBinary + " --kubeconfig " + RKE2KubeconfigFile + " get installations.operator.tigera.io default -o json")
		if err != nil {
			return "", fmt.Errorf("inspect existing Calico installation: %s: %w", strings.TrimSpace(stderr), err)
		}
		var installation struct {
			Status struct {
				CalicoVersion string `json:"calicoVersion"`
			} `json:"status"`
		}
		if err := json.Unmarshal([]byte(out), &installation); err != nil {
			return "", fmt.Errorf("decode existing Calico installation: %w", err)
		}
		version := installation.Status.CalicoVersion
		if version != calicoDefaultVersion && version != calicoLegacyVersion {
			return "", fmt.Errorf("existing Calico %q is not one of the supported selections; refusing to change its version", version)
		}
		state = version
	}
	if state == calicoLegacyVersion {
		return state, nil
	}
	if state == calicoDefaultVersion {
		if hasHygon {
			return "", fmt.Errorf("cluster is pinned to %s; adding Hygon nodes would require a cluster-wide downgrade to %s, which is not automatic", state, calicoLegacyVersion)
		}
		return state, nil
	}
	if hasHygon {
		return calicoLegacyVersion, nil
	}
	return calicoDefaultVersion, nil
}

func isHygonNode(conn calicoCommandRunner) (bool, error) {
	out, stderr, err := conn.RunCommand("uname -m")
	if err != nil {
		return false, fmt.Errorf("detect architecture: %s: %w", strings.TrimSpace(stderr), err)
	}
	arch, err := architecture.Normalize(out)
	if err != nil {
		return false, err
	}
	if arch != "amd64" {
		return false, nil
	}
	out, stderr, err = conn.RunCommand("cat /proc/cpuinfo")
	if err != nil {
		return false, fmt.Errorf("read CPU vendor: %s: %w", strings.TrimSpace(stderr), err)
	}
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(key) == "vendor_id" && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value) == "HygonGenuine", nil
		}
	}
	return false, fmt.Errorf("CPU vendor_id is missing; cannot select a Calico version")
}

// Read the existing HelmChartConfig itself; no separate version marker is needed.
func readCalicoState(conn calicoCommandRunner) (string, error) {
	out, stderr, err := conn.RunCommand(calicoStateCommand)
	if err != nil {
		return "", fmt.Errorf("%s: %w", strings.TrimSpace(stderr), err)
	}
	out = strings.TrimSpace(out)
	if out == "new" || out == "existing" {
		return out, nil
	}
	var config struct {
		Kind string `yaml:"kind"`
		Spec struct {
			ValuesContent string `yaml:"valuesContent"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(out), &config); err != nil {
		return "", err
	}
	if config.Kind != "HelmChartConfig" {
		return "", fmt.Errorf("invalid rke2-calico HelmChartConfig")
	}
	var values struct {
		Operator struct {
			Version string `yaml:"version"`
		} `yaml:"tigeraOperator"`
	}
	if err := yaml.Unmarshal([]byte(config.Spec.ValuesContent), &values); err != nil {
		return "", err
	}
	switch values.Operator.Version {
	case "v1.30.7":
		return calicoLegacyVersion, nil
	case "v1.34.3":
		return calicoDefaultVersion, nil
	case "":
		out, stderr, err = conn.RunCommand(calicoServerStateCommand)
		if err != nil {
			return "", fmt.Errorf("%s: %w", strings.TrimSpace(stderr), err)
		}
		return strings.TrimSpace(out), nil
	default:
		return "", fmt.Errorf("unsupported configured Calico Operator %q", values.Operator.Version)
	}
}
