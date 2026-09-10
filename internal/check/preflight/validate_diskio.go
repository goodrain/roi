package preflight

import (
	"fmt"
	"sync"

	"github.com/rainbond/rainbond-offline-installer/internal/check/diskio"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// DiskIOValidator blocks unusable disks and requires acceptance of slower disks.
type DiskIOValidator struct {
	cluster    *v1alpha1.Cluster
	sshManager scope.SSHManager
	check      func(scope.SSHConnection, string) (diskio.Result, error)
	confirm    func([]Finding) error
}

func NewDiskIOValidator(cluster *v1alpha1.Cluster, manager scope.SSHManager) *DiskIOValidator {
	return &DiskIOValidator{cluster: cluster, sshManager: manager, check: diskio.Check, confirm: confirmDiskIOWarnings}
}

func (*DiskIOValidator) Name() string { return "disk-io" }

func (v *DiskIOValidator) Validate(report *Report) error {
	if report == nil {
		return fmt.Errorf("disk IO report is required")
	}
	// Do not benchmark a host when earlier validation already blocks installation.
	if report.HasHardBlockers() {
		return nil
	}
	if v == nil || v.cluster == nil {
		return fmt.Errorf("disk IO cluster configuration is required")
	}
	var hosts []*v1alpha1.HostConfig
	for i := range v.cluster.Hosts {
		host := &v.cluster.Hosts[i]
		if v.cluster.HasRole(host.Name, "etcd") {
			hosts = append(hosts, host)
		}
	}
	if len(hosts) == 0 {
		return nil
	}
	if v.sshManager == nil {
		return fmt.Errorf("disk IO SSH manager is required")
	}
	logger.Log.Infof("message: [disk-io] Checking %d etcd node(s): P99 <= %g ms passes, >%g to %g ms requires confirmation, >%g ms is rejected; 5-second probe, 15-second retest near pass threshold", len(hosts), diskio.MaxP99Millis, diskio.MaxP99Millis, diskio.MaxWarningP99Millis, diskio.MaxWarningP99Millis)
	type outcome struct {
		result diskio.Result
		err    error
	}
	results := make([]outcome, len(hosts))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, host := range hosts {
		wg.Add(1)
		go func(i int, host *v1alpha1.HostConfig) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			conn, err := v.sshManager.Connect(host)
			if err != nil {
				results[i].err = err
				return
			}
			results[i].result, results[i].err = v.check(conn, diskio.EtcdWALPath)
		}(i, host)
	}
	wg.Wait()
	var warnings []Finding
	// Merge after joining: reports stay race-free and in configuration order.
	for i, host := range hosts {
		out := results[i]
		if out.err != nil {
			report.AddBlocker("storage.io.check_failed", host.Name, fmt.Sprintf("disk IO check could not complete for %s: %v; fix the error and rerun prepare", diskio.EtcdWALPath, out.err))
			continue
		}
		r := out.result
		detail := fmt.Sprintf("etcd WAL %s (tested filesystem at %s): sync P99 %.2f ms, automatic pass <= %g ms, reject > %g ms, %d samples", r.Path, r.TestDirectory, r.P99Millis, diskio.MaxP99Millis, diskio.MaxWarningP99Millis, r.Samples)
		if r.Retested {
			detail += " (15-second retest)"
		}
		switch {
		case r.Pass:
			report.AddInfo("storage.io.passed", host.Name, detail)
		case r.Warning:
			report.AddWarning("storage.io.latency_warning", host.Name, detail)
			warnings = append(warnings, Finding{Code: "storage.io.latency_warning", Host: host.Name, Message: detail})
		default:
			report.AddBlocker("storage.io.latency", host.Name, detail+"; improve disk performance and rerun prepare")
		}
	}
	// All measurements must finish first: a hard failure never offers an override.
	// Keeping consent in this shared gate covers prepare and every add-node path,
	// independently of generic skip-confirm / skip-production-check options.
	if len(warnings) > 0 && !report.HasHardBlockers() {
		if err := v.confirm(warnings); err != nil {
			report.AddBlocker("storage.io.unconfirmed", "prepare", err.Error())
		} else {
			report.AddInfo("storage.io.accepted", "prepare", "disk IO performance warnings explicitly accepted by the user")
		}
	}
	return nil
}
