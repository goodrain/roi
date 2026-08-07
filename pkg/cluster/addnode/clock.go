package addnode

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	addNodeEpochCommand              = "date +%s"
	maxAddNodeClockSkewSeconds int64 = 60
)

func validateAddNodeClockSkew(clusterScope *scope.ClusterScope, nodes []*v1alpha1.HostConfig) error {
	if clusterScope == nil || clusterScope.Cluster == nil || clusterScope.SSHManager == nil {
		return fmt.Errorf("cluster scope is not initialized for clock validation")
	}

	reference := clusterScope.Cluster.GetFirstServer()
	if reference == nil {
		return fmt.Errorf("no cluster server is available as a clock reference")
	}

	for _, node := range nodes {
		if node == nil {
			return fmt.Errorf("new node configuration is nil")
		}
		if node.Name == reference.Name {
			return fmt.Errorf("new node %s cannot also be used as the existing cluster clock reference", node.Name)
		}

		referenceEpoch, err := readHostEpoch(clusterScope.SSHManager, reference)
		if err != nil {
			return fmt.Errorf("failed to inspect clock on cluster reference %s: %w", reference.Name, err)
		}
		nodeEpoch, err := readHostEpoch(clusterScope.SSHManager, node)
		if err != nil {
			return fmt.Errorf("failed to inspect clock on new node %s: %w", node.Name, err)
		}

		skew := nodeEpoch - referenceEpoch
		direction := "ahead of"
		if skew < 0 {
			skew = -skew
			direction = "behind"
		}
		if skew <= maxAddNodeClockSkewSeconds {
			continue
		}

		return fmt.Errorf(
			"new node %s clock is %d seconds %s cluster reference %s, exceeding the allowed %d seconds; example (run on %s): %s",
			node.Name,
			skew,
			direction,
			reference.Name,
			maxAddNodeClockSkewSeconds,
			node.Name,
			clockSyncCommandExample(reference),
		)
	}

	return nil
}

func readHostEpoch(sshManager scope.SSHManager, host *v1alpha1.HostConfig) (int64, error) {
	conn, err := sshManager.Connect(host)
	if err != nil {
		return 0, err
	}

	stdout, stderr, err := conn.RunCommand(addNodeEpochCommand)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", strings.TrimSpace(stderr), err)
	}

	epoch, err := strconv.ParseInt(strings.TrimSpace(stdout), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("could not parse system clock value %q: %w", strings.TrimSpace(stdout), err)
	}
	return epoch, nil
}

func clockSyncCommandExample(reference *v1alpha1.HostConfig) string {
	address := reference.InternalAddress
	if address == "" {
		address = reference.Address
	}
	user := reference.User
	if user == "" {
		user = "root"
	}
	portOption := ""
	if reference.Port != 0 && reference.Port != 22 {
		portOption = fmt.Sprintf("-p %d ", reference.Port)
	}

	return fmt.Sprintf(
		`sudo timedatectl set-ntp false; SERVER_EPOCH=$(ssh %s%s@%s date +%%s); sudo date -s "@${SERVER_EPOCH}"; sudo hwclock --systohc --utc`,
		portOption,
		user,
		address,
	)
}
