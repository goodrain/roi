package preflight

import (
	"fmt"
	"io"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/internal/optimize"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
	"github.com/rainbond/rainbond-offline-installer/pkg/version"
)

type fakeSSHManager struct {
	connections map[string]*fakeSSHConnection
	connectErrs map[string]error
}

func (m *fakeSSHManager) Connect(host *v1alpha1.HostConfig) (scope.SSHConnection, error) {
	if err, ok := m.connectErrs[host.Name]; ok {
		return nil, err
	}
	conn, ok := m.connections[host.Name]
	if !ok {
		return nil, fmt.Errorf("no connection for host %s", host.Name)
	}
	return conn, nil
}

func (m *fakeSSHManager) Close() error { return nil }

type fakeCommandResult struct {
	stdout string
	stderr string
	err    error
}

type fakeSSHConnection struct {
	alive                 bool
	results               map[string]fakeCommandResult
	scriptResults         map[string]fakeCommandResult
	disableFirewallMutate bool
	disableSELinuxMutate  bool
	disableSysctlMutate   bool
	disableModulesMutate  bool
	disableLimitsMutate   bool
	disableAppArmorMutate bool
	onSysctlP             func(*fakeSSHConnection)
}

func (c *fakeSSHConnection) RunCommand(cmd string) (stdout, stderr string, err error) {
	switch cmd {
	case "swapoff -a":
		if c.results != nil {
			c.results[swapSummaryCommand] = fakeCommandResult{stdout: ""}
		}
	case "systemctl stop firewalld && systemctl disable firewalld 2>/dev/null":
		if c.results != nil && !c.disableFirewallMutate {
			c.results[firewalldStatusCommand] = fakeCommandResult{stdout: "inactive\n"}
		}
	case "ufw disable 2>/dev/null":
		if c.results != nil && !c.disableFirewallMutate {
			c.results[ufwStatusCommand] = fakeCommandResult{stdout: "Status: inactive\n"}
		}
	case "setenforce 0 2>/dev/null":
		if c.results != nil && !c.disableSELinuxMutate {
			c.results[selinuxStatusCommand] = fakeCommandResult{stdout: "Permissive\n"}
		}
	case "sysctl -p":
		if c.results != nil && !c.disableSysctlMutate {
			c.results[sysctlConfiguredCommand] = fakeCommandResult{stdout: "configured\n"}
		}
		if c.onSysctlP != nil {
			c.onSysctlP(c)
		}
	}
	result, ok := c.results[cmd]
	if !ok {
		return "", "", fmt.Errorf("unexpected command: %s", cmd)
	}
	return result.stdout, result.stderr, result.err
}

func (c *fakeSSHConnection) RunCommandStream(cmd string, stdout, stderr io.Writer) error {
	return fmt.Errorf("unexpected stream command: %s", cmd)
}

func (c *fakeSSHConnection) RunScript(script string) (stdout, stderr string, err error) {
	result, ok := c.scriptResults[script]
	if !ok {
		switch {
		case strings.Contains(script, "/etc/modules-load.d/rainbond.conf"):
			if c.results != nil && !c.disableModulesMutate {
				c.results[modulesConfiguredCommand] = fakeCommandResult{stdout: "exists\n"}
			}
		case strings.Contains(script, "/etc/security/limits.d/rainbond.conf"):
			if c.results != nil && !c.disableLimitsMutate {
				c.results[limitsConfiguredCommand] = fakeCommandResult{stdout: "exists\n"}
			}
		case strings.Contains(script, "/etc/NetworkManager/conf.d/rke2-canal.conf"):
			if c.results != nil {
				c.results[networkManagerCanalConfiguredCommandForTest] = fakeCommandResult{stdout: "configured\n"}
				c.results[nmCloudSetupUnitsCommandForTest] = fakeCommandResult{stdout: ""}
			}
		case strings.Contains(script, optimize.AppArmorSysctlFilePath):
			if c.results != nil && !c.disableAppArmorMutate {
				c.results[optimize.InspectAppArmorCommand] = fakeCommandResult{
					stdout: "knob=0\napparmor_enabled=Y\ncontainerd_version=absent\nmanaged_file=present_managed\nboot_persisted=0\nboot_source=/etc/sysctl.d/99-rainbond-apparmor.conf\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n",
				}
			}
		case strings.Contains(script, "/etc/sysctl.conf"):
			if c.results != nil && !c.disableSysctlMutate {
				c.results[sysctlConfiguredCommand] = fakeCommandResult{stdout: "configured\n"}
			}
		}
		return "", "", nil
	}
	return result.stdout, result.stderr, result.err
}

func (c *fakeSSHConnection) Upload(localPath, remotePath string) error {
	return fmt.Errorf("unexpected upload")
}

func (c *fakeSSHConnection) Download(remotePath, localPath string) error {
	return fmt.Errorf("unexpected download")
}

func (c *fakeSSHConnection) Close() error { return nil }

func (c *fakeSSHConnection) IsAlive() bool { return c.alive }

func validPreflightCluster() *v1alpha1.Cluster {
	return &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{
				Name:            "node1",
				Address:         "10.0.0.1",
				InternalAddress: "10.0.0.1",
				User:            "root",
				Password:        "secret",
			},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"node1"},
			Master: []string{"node1"},
		},
		Kubernetes: v1alpha1.KubernetesConfig{Version: "v1.31.6+rke2r1"},
		Rainbond:   v1alpha1.RainbondConfig{Version: version.RainbondVersion},
	}
}

func healthyPrepareCommands() map[string]fakeCommandResult {
	return map[string]fakeCommandResult{
		"id -u":               {stdout: "0\n"},
		"uname -m":            {stdout: "x86_64\n"},
		"uname -r":            {stdout: "5.15.0\n"},
		cpuCountCommand:       {stdout: "4\n"},
		memoryTotalCommand:    {stdout: "8388608\n"},
		"systemctl --version": {stdout: "systemd 252\n"},
		"timedatectl show --property=NTPSynchronized --value 2>/dev/null": {stdout: "yes\n"},
		"date +%s": {stdout: "1000\n"},
		"test -f /etc/resolv.conf && cat /etc/resolv.conf":                    {stdout: "nameserver 10.10.10.10\n"},
		internalAddressBoundCommand("10.0.0.1"):                               {stdout: "present\n"},
		availableSpaceCommand("/var/lib/rancher/rke2"):                        spaceResultGiB(80),
		availableSpaceCommand("/opt/rainbond"):                                spaceResultGiB(120),
		firewalldStatusCommand:                                                {stdout: "inactive\n"},
		ufwStatusCommand:                                                      {stdout: "Status: inactive\n"},
		selinuxStatusCommand:                                                  {stdout: "Not installed\n"},
		swapSummaryCommand:                                                    {stdout: ""},
		sysctlConfiguredCommand:                                               {stdout: "configured\n"},
		modulesConfiguredCommand:                                              {stdout: "exists\n"},
		limitsConfiguredCommand:                                               {stdout: "exists\n"},
		networkManagerPresentCommandForTest:                                   {stdout: "missing\n"},
		optimize.InspectAppArmorCommand:                                       {stdout: "knob=absent\napparmor_enabled=absent\ncontainerd_version=absent\nmanaged_file=absent\nboot_persisted=none\nboot_source=\nboot_conflict=\nrun_conflict=\nprocps_conflict=\n"},
		rke2InstalledCommand:                                                  {stdout: "missing\n"},
		rke2VersionCommand:                                                    {stdout: ""},
		kubeletStatusCommand:                                                  {stdout: "inactive\n"},
		kubernetesServiceStatusCommand("kube-apiserver"):                      {stdout: "inactive\n"},
		kubernetesServiceStatusCommand("kube-controller-manager"):             {stdout: "inactive\n"},
		kubernetesServiceStatusCommand("kube-scheduler"):                      {stdout: "inactive\n"},
		kubernetesServiceStatusCommand("etcd"):                                {stdout: "inactive\n"},
		"systemctl stop firewalld && systemctl disable firewalld 2>/dev/null": {stdout: ""},
		"ufw disable 2>/dev/null":                                             {stdout: ""},
		"setenforce 0 2>/dev/null":                                            {stdout: ""},
		"sed -i 's/^SELINUX=enforcing/SELINUX=disabled/' /etc/selinux/config 2>/dev/null": {stdout: ""},
		"swapoff -a":                       {stdout: ""},
		"sed -i '/swap/s/^/#/' /etc/fstab": {stdout: ""},
		"grep -q 'Rainbond System Optimization' /etc/sysctl.conf": {stdout: ""},
		"lsmod | grep -q br_netfilter":                            {stdout: ""},
		"lsmod | grep -q ip_vs":                                   {stdout: ""},
		"lsmod | grep -q ip_vs_rr":                                {stdout: ""},
		"lsmod | grep -q ip_vs_wrr":                               {stdout: ""},
		"lsmod | grep -q ip_vs_sh":                                {stdout: ""},
		"lsmod | grep -q nf_conntrack":                            {stdout: ""},
		"modprobe br_netfilter":                                   {stdout: ""},
		"modprobe ip_vs":                                          {stdout: ""},
		"modprobe ip_vs_rr":                                       {stdout: ""},
		"modprobe ip_vs_wrr":                                      {stdout: ""},
		"modprobe ip_vs_sh":                                       {stdout: ""},
		"modprobe nf_conntrack":                                   {stdout: ""},
		"cp /etc/sysctl.conf /etc/sysctl.conf.bak":                {stdout: ""},
		"sysctl -p":                                               {stdout: ""},
	}
}

func withCommandOverrides(base map[string]fakeCommandResult, overrides map[string]fakeCommandResult) map[string]fakeCommandResult {
	merged := make(map[string]fakeCommandResult, len(base)+len(overrides))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range overrides {
		merged[key] = value
	}
	return merged
}

func internalAddressBoundCommand(address string) string {
	return fmt.Sprintf("ip -o addr show | grep -F -w '%s' >/dev/null && echo present || echo missing", address)
}

func hasFindingCode(findings []Finding, code string) bool {
	for _, finding := range findings {
		if finding.Code == code {
			return true
		}
	}
	return false
}

func hasFindingCodePrefix(findings []Finding, prefix string) bool {
	for _, finding := range findings {
		if strings.HasPrefix(finding.Code, prefix) {
			return true
		}
	}
	return false
}

func hasFindingMessage(findings []Finding, substring string) bool {
	for _, finding := range findings {
		if strings.Contains(finding.Message, substring) {
			return true
		}
	}
	return false
}
