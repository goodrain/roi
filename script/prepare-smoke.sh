#!/usr/bin/env bash

set -uo pipefail

failures=0
warnings=0

log_section() {
  printf '\n== %s ==\n' "$1"
}

log_pass() {
  printf '[PASS] %s\n' "$1"
}

log_warn() {
  warnings=$((warnings + 1))
  printf '[WARN] %s\n' "$1"
}

log_fail() {
  failures=$((failures + 1))
  printf '[FAIL] %s\n' "$1"
}

expect_file() {
  local file="$1"
  if [[ -f "$file" ]]; then
    log_pass "found $file"
  else
    log_fail "missing $file"
  fi
}

expect_file_contains() {
  local file="$1"
  local needle="$2"
  local desc="$3"

  if [[ ! -f "$file" ]]; then
    log_fail "$desc ($file missing)"
    return
  fi

  if grep -Fqx "$needle" "$file" >/dev/null 2>&1 || grep -Fq "$needle" "$file" >/dev/null 2>&1; then
    log_pass "$desc"
  else
    log_fail "$desc"
  fi
}

expect_sysctl() {
  local key="$1"
  local expected="$2"
  local actual

  if ! command -v sysctl >/dev/null 2>&1; then
    log_warn "sysctl command not found, skipped runtime check for $key"
    return
  fi

  actual="$(sysctl -n "$key" 2>/dev/null || true)"
  if [[ "$actual" == "$expected" ]]; then
    log_pass "sysctl $key=$expected"
  elif [[ -z "$actual" ]]; then
    log_fail "sysctl $key is unavailable or empty (expected $expected)"
  else
    log_fail "sysctl $key=$actual (expected $expected)"
  fi
}

expect_module_loaded() {
  local module="$1"

  if ! command -v lsmod >/dev/null 2>&1; then
    log_warn "lsmod command not found, skipped module check for $module"
    return
  fi

  if lsmod | awk '{print $1}' | grep -Fx "$module" >/dev/null 2>&1; then
    log_pass "kernel module $module loaded"
  else
    log_fail "kernel module $module not loaded"
  fi
}

expect_linux() {
  if [[ "$(uname -s)" != "Linux" ]]; then
    echo "This smoke script must run on a Linux host."
    exit 2
  fi
}

check_swap() {
  log_section "Swap"

  if ! command -v swapon >/dev/null 2>&1; then
    log_warn "swapon command not found, skipped swap check"
    return
  fi

  local output
  output="$(swapon --noheadings --summary 2>/dev/null || true)"
  if [[ -z "${output// }" ]]; then
    log_pass "swap is disabled"
  else
    log_fail "swap is still enabled: $output"
  fi
}

check_firewall() {
  log_section "Firewall"

  if command -v systemctl >/dev/null 2>&1; then
    local firewalld_state
    firewalld_state="$(systemctl is-active firewalld 2>/dev/null || echo inactive)"
    if [[ "$firewalld_state" == "active" ]]; then
      log_fail "firewalld is active"
    else
      log_pass "firewalld is not active"
    fi
  else
    log_warn "systemctl not found, skipped firewalld check"
  fi

  if command -v ufw >/dev/null 2>&1; then
    local ufw_state
    ufw_state="$(ufw status 2>/dev/null | head -1 || true)"
    if [[ "$ufw_state" == "Status: active" ]]; then
      log_fail "ufw is active"
    else
      log_pass "ufw is not active"
    fi
  else
    log_pass "ufw not installed"
  fi
}

check_selinux() {
  log_section "SELinux"

  if ! command -v getenforce >/dev/null 2>&1; then
    log_pass "SELinux tools not installed"
    return
  fi

  local mode
  mode="$(getenforce 2>/dev/null || true)"
  if [[ "$mode" == "Enforcing" ]]; then
    log_fail "SELinux is Enforcing"
  else
    log_pass "SELinux mode is ${mode:-unknown}"
  fi
}

check_files() {
  log_section "Managed Files"

  expect_file_contains /etc/sysctl.conf "Rainbond System Optimization" "sysctl marker present"
  expect_file /etc/modules-load.d/rainbond.conf
  expect_file /etc/security/limits.d/rainbond.conf

  local module
  for module in br_netfilter ip_vs ip_vs_rr ip_vs_wrr ip_vs_sh nf_conntrack; do
    expect_file_contains /etc/modules-load.d/rainbond.conf "$module" "module $module configured for auto-load"
  done

  local limit_line
  while IFS= read -r limit_line; do
    [[ -z "$limit_line" ]] && continue
    expect_file_contains /etc/security/limits.d/rainbond.conf "$limit_line" "limits contains '$limit_line'"
  done <<'EOF'
* soft nofile 1024000
* hard nofile 1024000
* soft nproc 1024000
* hard nproc 1024000
* soft memlock unlimited
* hard memlock unlimited
EOF
}

check_networkmanager() {
  log_section "NetworkManager"

  local nm_present=false
  if command -v systemctl >/dev/null 2>&1 && systemctl cat NetworkManager.service >/dev/null 2>&1; then
    nm_present=true
  elif [[ -d /etc/NetworkManager ]]; then
    nm_present=true
  fi

  if [[ "$nm_present" != true ]]; then
    log_pass "NetworkManager not installed"
    return
  fi

  expect_file_contains /etc/NetworkManager/conf.d/rke2-canal.conf "[keyfile]" "rke2-canal keyfile section present"
  expect_file_contains /etc/NetworkManager/conf.d/rke2-canal.conf \
    "unmanaged-devices=interface-name:flannel*;interface-name:cali*;interface-name:tunl*;interface-name:vxlan.calico;interface-name:vxlan-v6.calico;interface-name:wireguard.cali;interface-name:wg-v6.cali" \
    "NetworkManager ignores RKE2 canal interfaces"

  if ! command -v systemctl >/dev/null 2>&1; then
    log_warn "systemctl not found, skipped nm-cloud-setup unit check"
    return
  fi

  local unit enabled active
  for unit in nm-cloud-setup.service nm-cloud-setup.timer; do
    if ! systemctl cat "$unit" >/dev/null 2>&1; then
      log_pass "$unit not installed"
      continue
    fi

    enabled="$(systemctl is-enabled "$unit" 2>/dev/null || true)"
    active="$(systemctl is-active "$unit" 2>/dev/null || true)"
    if [[ "$enabled" == "enabled" || "$active" == "active" || "$active" == "activating" ]]; then
      log_fail "$unit enabled=$enabled active=$active"
    else
      log_pass "$unit disabled/inactive (enabled=$enabled active=$active)"
    fi
  done
}

check_runtime_modules() {
  log_section "Runtime Kernel Modules"

  local module
  for module in br_netfilter ip_vs ip_vs_rr ip_vs_wrr ip_vs_sh nf_conntrack; do
    expect_module_loaded "$module"
  done
}

check_runtime_sysctls() {
  log_section "Runtime Sysctl"

  while IFS='=' read -r key value; do
    [[ -z "$key" ]] && continue
    expect_sysctl "$key" "$value"
  done <<'EOF'
net.bridge.bridge-nf-call-ip6tables=1
net.bridge.bridge-nf-call-iptables=1
net.ipv4.ip_forward=1
net.ipv4.conf.all.forwarding=1
net.ipv4.neigh.default.gc_thresh1=4096
net.ipv4.neigh.default.gc_thresh2=6144
net.ipv4.neigh.default.gc_thresh3=8192
kernel.perf_event_paranoid=-1
net.core.rmem_max=16777216
fs.inotify.max_user_watches=524288
fs.file-max=2097152
fs.inotify.max_user_instances=8192
fs.inotify.max_queued_events=16384
vm.max_map_count=262144
net.core.netdev_max_backlog=16384
net.core.wmem_max=16777216
net.core.somaxconn=32768
net.ipv4.tcp_max_syn_backlog=8096
net.ipv6.conf.all.disable_ipv6=1
net.ipv6.conf.default.disable_ipv6=1
net.ipv6.conf.lo.disable_ipv6=1
vm.swappiness=0
net.ipv4.conf.default.accept_source_route=0
net.ipv4.conf.all.accept_source_route=0
net.ipv4.conf.default.promote_secondaries=1
net.ipv4.conf.all.promote_secondaries=1
net.ipv4.conf.all.rp_filter=0
net.ipv4.conf.default.rp_filter=0
net.ipv4.conf.default.arp_announce=2
net.ipv4.conf.lo.arp_announce=2
net.ipv4.conf.all.arp_announce=2
EOF
}

print_summary() {
  log_section "Summary"
  printf 'Failures: %d\n' "$failures"
  printf 'Warnings: %d\n' "$warnings"

  if [[ "$failures" -gt 0 ]]; then
    exit 1
  fi
}

main() {
  expect_linux
  check_swap
  check_firewall
  check_selinux
  check_files
  check_networkmanager
  check_runtime_modules
  check_runtime_sysctls
  print_summary
}

main "$@"
