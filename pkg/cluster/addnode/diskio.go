package addnode

import (
	"fmt"

	"github.com/rainbond/rainbond-offline-installer/internal/check/preflight"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

func validateAddNodeDiskIO(cs *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	if cs == nil || cs.Cluster == nil {
		return fmt.Errorf("cluster scope is required for disk IO validation")
	}
	// Keep roles, but restrict probes to the nodes being added, never live peers.
	cluster := *cs.Cluster
	cluster.Hosts = make([]v1alpha1.HostConfig, 0, len(nodes))
	for _, host := range nodes {
		if host == nil {
			return fmt.Errorf("nil new node in disk IO validation")
		}
		cluster.Hosts = append(cluster.Hosts, *host)
	}
	report := preflight.NewReport()
	if err := preflight.NewDiskIOValidator(&cluster, cs.SSHManager).Validate(report); err != nil {
		return err
	}
	for _, finding := range report.Infos {
		logger.Log.Infof("message: [disk-io] %s: %s", finding.Host, finding.Message)
	}
	for _, finding := range report.Blockers {
		logger.Log.Errorf("error: [disk-io] %s: %s", finding.Host, finding.Message)
	}
	for _, finding := range report.Warnings {
		logger.Log.Warnf("warning: [disk-io] %s: %s", finding.Host, finding.Message)
	}
	if report.HasHardBlockers() {
		return fmt.Errorf("disk IO validation blocked node addition: %s", preflight.SummarizeBlockingIssues(report))
	}
	return nil
}
