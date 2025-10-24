package optimize

import "github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"

// OptimizeConfig 优化配置
type OptimizeConfig struct {
	Firewall FirewallConfig
	SELinux  SELinuxConfig
	Swap     SwapConfig
	Sysctl   SysctlConfig
	Limits   LimitsConfig
}

// FirewallConfig 防火墙配置
type FirewallConfig struct {
	Disable bool // 是否禁用防火墙
}

// SELinuxConfig SELinux配置
type SELinuxConfig struct {
	Disable bool // 是否禁用SELinux
}

// SwapConfig Swap配置
type SwapConfig struct {
	Disable bool // 是否禁用Swap
}

// SysctlConfig 系统参数配置
type SysctlConfig struct {
	Optimize   bool              // 是否优化系统参数
	Parameters map[string]string // 自定义参数
}

// LimitsConfig 系统限制配置
type LimitsConfig struct {
	Optimize bool // 是否优化系统限制
}

// OptimizeResult 优化结果
type OptimizeResult struct {
	HostName string
	HostIP   string
	Success  bool
	Steps    []StepResult
	Error    string
}

// StepResult 步骤结果
type StepResult struct {
	Name    string
	Success bool
	Message string
	Skipped bool
}

// HostOptimizeConfig 主机优化配置
type HostOptimizeConfig struct {
	Host   *v1alpha1.HostConfig
	Config *OptimizeConfig
}

// 默认sysctl参数
var DefaultSysctlParams = map[string]string{
	// 网络桥接设置
	"net.bridge.bridge-nf-call-ip6tables": "1",
	"net.bridge.bridge-nf-call-iptables":  "1",
	"net.ipv4.ip_forward":                 "1",
	"net.ipv4.conf.all.forwarding":        "1",

	// 邻居表设置
	"net.ipv4.neigh.default.gc_thresh1": "4096",
	"net.ipv4.neigh.default.gc_thresh2": "6144",
	"net.ipv4.neigh.default.gc_thresh3": "8192",

	// 性能监控
	"kernel.perf_event_paranoid": "-1",

	// 内核参数
	"net.core.rmem_max":         "16777216",
	"fs.inotify.max_user_watches": "524288",

	// 文件系统限制
	"fs.file-max":                    "2097152",
	"fs.inotify.max_user_instances":  "8192",
	"fs.inotify.max_queued_events":   "16384",
	"vm.max_map_count":               "262144",

	// 网络性能调优
	"net.core.netdev_max_backlog":  "16384",
	"net.core.wmem_max":            "16777216",
	"net.core.somaxconn":           "32768",
	"net.ipv4.tcp_max_syn_backlog": "8096",

	// 禁用IPv6 (可选)
	"net.ipv6.conf.all.disable_ipv6":     "1",
	"net.ipv6.conf.default.disable_ipv6": "1",
	"net.ipv6.conf.lo.disable_ipv6":      "1",

	// 内存设置
	"vm.swappiness": "0",

	// 安全设置
	"net.ipv4.conf.default.accept_source_route": "0",
	"net.ipv4.conf.all.accept_source_route":     "0",
	"net.ipv4.conf.default.promote_secondaries": "1",
	"net.ipv4.conf.all.promote_secondaries":     "1",

	// 源路由验证
	"net.ipv4.conf.all.rp_filter":          "0",
	"net.ipv4.conf.default.rp_filter":      "0",
	"net.ipv4.conf.default.arp_announce":   "2",
	"net.ipv4.conf.lo.arp_announce":        "2",
	"net.ipv4.conf.all.arp_announce":       "2",
}

// 默认系统限制
var DefaultSystemLimits = []string{
	"* soft nofile 1024000",
	"* hard nofile 1024000",
	"* soft nproc 1024000",
	"* hard nproc 1024000",
	"* soft memlock unlimited",
	"* hard memlock unlimited",
}

// 需要加载的内核模块
var RequiredKernelModules = []string{
	"br_netfilter",
	"ip_vs",
	"ip_vs_rr",
	"ip_vs_wrr",
	"ip_vs_sh",
	"nf_conntrack",
}
