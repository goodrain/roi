package service

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// SystemServiceImpl implements SystemService
type SystemServiceImpl struct {
	machineScope *scope.MachineScope
}

// Name returns the service name
func (s *SystemServiceImpl) Name() string {
	return "SystemService"
}

// PreCheck performs pre-installation checks
func (s *SystemServiceImpl) PreCheck() error {
	conn := s.machineScope.Connection

	// Check if systemd is running
	stdout, _, err := conn.RunCommand("pidof systemd")
	if err != nil || stdout == "" {
		return fmt.Errorf("systemd is not running")
	}

	return nil
}

// Install performs the installation (system optimization)
func (s *SystemServiceImpl) Install() error {
	if err := s.DisableSELinux(); err != nil {
		return fmt.Errorf("failed to disable SELinux: %w", err)
	}

	if err := s.ConfigureFirewall(); err != nil {
		return fmt.Errorf("failed to configure firewall: %w", err)
	}

	if err := s.ConfigureKernelParameters(); err != nil {
		return fmt.Errorf("failed to configure kernel parameters: %w", err)
	}

	if err := s.SyncTime(); err != nil {
		return fmt.Errorf("failed to sync time: %w", err)
	}

	if err := s.OptimizeSystem(); err != nil {
		return fmt.Errorf("failed to optimize system: %w", err)
	}

	return nil
}

// PostCheck performs post-installation verification
func (s *SystemServiceImpl) PostCheck() error {
	conn := s.machineScope.Connection

	// Check SELinux status
	stdout, _, _ := conn.RunCommand("getenforce")
	if strings.TrimSpace(stdout) != "Disabled" && strings.TrimSpace(stdout) != "Permissive" {
		return fmt.Errorf("SELinux is not disabled: %s", stdout)
	}

	// Check if swap is disabled
	stdout, _, _ = conn.RunCommand("swapon --show")
	if strings.TrimSpace(stdout) != "" {
		return fmt.Errorf("swap is not disabled")
	}

	return nil
}

// ConfigureFirewall configures firewall rules
func (s *SystemServiceImpl) ConfigureFirewall() error {
	conn := s.machineScope.Connection

	// Check if firewalld is running
	_, _, err := conn.RunCommand("systemctl is-active firewalld")
	if err == nil {
		// Firewalld is running, stop and disable it
		_, stderr, err := conn.RunCommand("systemctl stop firewalld && systemctl disable firewalld")
		if err != nil {
			return fmt.Errorf("failed to stop firewalld (stderr: %s): %w", stderr, err)
		}
	}

	// Check if ufw is running
	_, _, err = conn.RunCommand("systemctl is-active ufw")
	if err == nil {
		// UFW is running, stop and disable it
		_, stderr, err := conn.RunCommand("systemctl stop ufw && systemctl disable ufw")
		if err != nil {
			return fmt.Errorf("failed to stop ufw (stderr: %s): %w", stderr, err)
		}
	}

	// TODO: In production, configure proper firewall rules instead of disabling

	return nil
}

// DisableSELinux disables SELinux
func (s *SystemServiceImpl) DisableSELinux() error {
	conn := s.machineScope.Connection

	// Check if SELinux config exists
	exists, _ := s.machineScope.ClusterScope.FileManager.FileExists(conn, "/etc/selinux/config")
	if !exists {
		// SELinux not installed, skip
		return nil
	}

	// Set SELinux to permissive mode immediately
	conn.RunCommand("setenforce 0 2>/dev/null || true")

	// Disable SELinux permanently
	script := `
sed -i 's/^SELINUX=enforcing/SELINUX=disabled/g' /etc/selinux/config
sed -i 's/^SELINUX=permissive/SELINUX=disabled/g' /etc/selinux/config
`
	_, stderr, err := conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to disable SELinux (stderr: %s): %w", stderr, err)
	}

	return nil
}

// ConfigureKernelParameters configures kernel parameters for Kubernetes
func (s *SystemServiceImpl) ConfigureKernelParameters() error {
	conn := s.machineScope.Connection

	// Kernel parameters for Kubernetes
	script := `
# Disable swap
swapoff -a
sed -i '/swap/d' /etc/fstab

# Load kernel modules
modprobe br_netfilter
modprobe overlay
modprobe ip_vs
modprobe ip_vs_rr
modprobe ip_vs_wrr
modprobe ip_vs_sh

# Make modules load on boot
cat > /etc/modules-load.d/kubernetes.conf <<EOF
br_netfilter
overlay
ip_vs
ip_vs_rr
ip_vs_wrr
ip_vs_sh
EOF

# Configure sysctl parameters
cat > /etc/sysctl.d/kubernetes.conf <<EOF
# Enable IP forwarding
net.ipv4.ip_forward = 1
net.bridge.bridge-nf-call-iptables = 1
net.bridge.bridge-nf-call-ip6tables = 1

# Disable IPv6
net.ipv6.conf.all.disable_ipv6 = 0
net.ipv6.conf.default.disable_ipv6 = 0

# File system parameters
fs.file-max = 2097152
fs.inotify.max_user_watches = 524288
fs.inotify.max_user_instances = 8192

# Network parameters
net.core.somaxconn = 32768
net.ipv4.tcp_max_syn_backlog = 8096
net.core.netdev_max_backlog = 16384

# VM parameters
vm.max_map_count = 262144
vm.swappiness = 0
EOF

# Apply sysctl parameters
sysctl -p /etc/sysctl.d/kubernetes.conf
`

	_, stderr, err := conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to configure kernel parameters (stderr: %s): %w", stderr, err)
	}

	return nil
}

// SyncTime synchronizes system time with NTP servers
func (s *SystemServiceImpl) SyncTime() error {
	conn := s.machineScope.Connection
	cluster := s.machineScope.ClusterScope.Cluster

	// Get NTP servers from configuration
	ntpServers := cluster.System.NtpServers
	if len(ntpServers) == 0 {
		ntpServers = []string{"ntp.aliyun.com", "time1.cloud.tencent.com"}
	}

	// Install chrony if not present
	_, _, err := conn.RunCommand("command -v chronyd")
	if err != nil {
		// Try to install chrony
		_, _, err = conn.RunCommand("yum install -y chrony || apt-get install -y chrony")
		if err != nil {
			// If installation fails, just skip time sync
			return nil
		}
	}

	// Configure chrony
	script := fmt.Sprintf(`
# Backup original config
cp /etc/chrony.conf /etc/chrony.conf.bak 2>/dev/null || cp /etc/chrony/chrony.conf /etc/chrony/chrony.conf.bak 2>/dev/null || true

# Configure NTP servers
cat > /etc/chrony.conf <<EOF
# NTP servers
%s

# Other settings
driftfile /var/lib/chrony/drift
makestep 1.0 3
rtcsync
logdir /var/log/chrony
EOF

# Restart chrony
systemctl restart chronyd
systemctl enable chronyd
`, func() string {
		var servers []string
		for _, server := range ntpServers {
			servers = append(servers, fmt.Sprintf("server %s iburst", server))
		}
		return strings.Join(servers, "\n")
	}())

	_, _, err = conn.RunScript(script)
	if err != nil {
		// Time sync is not critical, just log and continue
		return nil
	}

	return nil
}

// OptimizeSystem performs general system optimizations
func (s *SystemServiceImpl) OptimizeSystem() error {
	conn := s.machineScope.Connection

	// System optimization script
	script := `
# Increase file descriptor limits
cat > /etc/security/limits.d/kubernetes.conf <<EOF
* soft nofile 655360
* hard nofile 655360
* soft nproc 655360
* hard nproc 655360
* soft memlock unlimited
* hard memlock unlimited
EOF

# Configure systemd limits
mkdir -p /etc/systemd/system.conf.d
cat > /etc/systemd/system.conf.d/kubernetes.conf <<EOF
[Manager]
DefaultLimitNOFILE=1048576
DefaultLimitNPROC=1048576
DefaultLimitCORE=infinity
DefaultLimitMEMLOCK=infinity
EOF

# Reload systemd
systemctl daemon-reload

# Disable unnecessary services
systemctl stop postfix 2>/dev/null || true
systemctl disable postfix 2>/dev/null || true
`

	_, stderr, err := conn.RunScript(script)
	if err != nil {
		return fmt.Errorf("failed to optimize system (stderr: %s): %w", stderr, err)
	}

	return nil
}
