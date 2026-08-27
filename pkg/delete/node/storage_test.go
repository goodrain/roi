package node

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

type fakeSSHManager struct {
	connections  map[string]*fakeSSHConnection
	connectCalls []string
}

func (m *fakeSSHManager) Connect(host *v1alpha1.HostConfig) (scope.SSHConnection, error) {
	m.connectCalls = append(m.connectCalls, host.Name)
	conn, ok := m.connections[host.Name]
	if !ok {
		return nil, fmt.Errorf("no connection for host %s", host.Name)
	}
	return conn, nil
}

func (m *fakeSSHManager) Close() error { return nil }

type fakeSSHConnection struct {
	results    map[string]commandResult
	commands   []string
	runCommand func(string) (string, string, error)
}

type commandResult struct {
	stdout string
	stderr string
	err    error
}

func (c *fakeSSHConnection) RunCommand(cmd string) (stdout, stderr string, err error) {
	c.commands = append(c.commands, cmd)
	if c.runCommand != nil {
		return c.runCommand(cmd)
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
	return "", "", fmt.Errorf("unexpected script: %s", script)
}

func (c *fakeSSHConnection) Upload(localPath, remotePath string) error {
	return fmt.Errorf("unexpected upload")
}

func (c *fakeSSHConnection) Download(remotePath, localPath string) error {
	return fmt.Errorf("unexpected download")
}

func (c *fakeSSHConnection) Close() error { return nil }

func (c *fakeSSHConnection) IsAlive() bool { return true }

func TestFindNodeLocalPathVolumeUsagesReturnsOnlyTargetNodeClaims(t *testing.T) {
	conn := &fakeSSHConnection{
		results: map[string]commandResult{
			kubectlGetPersistentVolumesJSONCmd: {
				stdout: `{
  "items": [
    {
      "metadata": {"name": "pv-local-worker1"},
      "spec": {
        "storageClassName": "local-path",
        "claimRef": {"namespace": "rbd-system", "name": "mysql-data"},
        "nodeAffinity": {
          "required": {
            "nodeSelectorTerms": [
              {
                "matchExpressions": [
                  {"key": "kubernetes.io/hostname", "operator": "In", "values": ["worker1"]}
                ]
              }
            ]
          }
        }
      },
      "status": {"phase": "Bound"}
    },
    {
      "metadata": {"name": "pv-local-worker2"},
      "spec": {
        "storageClassName": "local-path",
        "claimRef": {"namespace": "rbd-system", "name": "cache-data"},
        "nodeAffinity": {
          "required": {
            "nodeSelectorTerms": [
              {
                "matchExpressions": [
                  {"key": "kubernetes.io/hostname", "operator": "In", "values": ["worker2"]}
                ]
              }
            ]
          }
        }
      },
      "status": {"phase": "Bound"}
    },
    {
      "metadata": {"name": "pv-nfs-worker1"},
      "spec": {
        "storageClassName": "nfs-storage",
        "claimRef": {"namespace": "rbd-system", "name": "shared-data"},
        "nodeAffinity": {
          "required": {
            "nodeSelectorTerms": [
              {
                "matchExpressions": [
                  {"key": "kubernetes.io/hostname", "operator": "In", "values": ["worker1"]}
                ]
              }
            ]
          }
        }
      },
      "status": {"phase": "Bound"}
    }
  ]
}`,
			},
		},
	}

	usages, err := findNodeLocalPathVolumeUsages(conn, "worker1")
	if err != nil {
		t.Fatalf("findNodeLocalPathVolumeUsages() error = %v", err)
	}
	if len(usages) != 1 {
		t.Fatalf("len(usages) = %d, want 1 (%#v)", len(usages), usages)
	}
	if usages[0].PersistentVolume != "pv-local-worker1" {
		t.Fatalf("PersistentVolume = %q, want pv-local-worker1", usages[0].PersistentVolume)
	}
	if usages[0].PersistentVolumeClaim != "rbd-system/mysql-data" {
		t.Fatalf("PersistentVolumeClaim = %q, want rbd-system/mysql-data", usages[0].PersistentVolumeClaim)
	}
}

func TestDeleteNodeBlocksWhenLocalPathVolumesExist(t *testing.T) {
	logger.InitForTest()

	cluster := &v1alpha1.Cluster{
		Hosts: []v1alpha1.HostConfig{
			{Name: "master1", Address: "10.0.0.10", InternalAddress: "10.0.0.10", User: "root", Password: "secret"},
			{Name: "worker1", Address: "10.0.0.11", InternalAddress: "10.0.0.11", User: "root", Password: "secret"},
		},
		RoleGroups: v1alpha1.RoleGroups{
			Etcd:   []string{"master1"},
			Master: []string{"master1"},
			Worker: []string{"worker1"},
		},
	}

	manager := &fakeSSHManager{
		connections: map[string]*fakeSSHConnection{
			"master1": {
				results: map[string]commandResult{
					kubectlGetPersistentVolumesJSONCmd: {
						stdout: `{
  "items": [
    {
      "metadata": {"name": "pv-local-worker1"},
      "spec": {
        "storageClassName": "local-path",
        "claimRef": {"namespace": "rbd-system", "name": "mysql-data"},
        "nodeAffinity": {
          "required": {
            "nodeSelectorTerms": [
              {
                "matchExpressions": [
                  {"key": "kubernetes.io/hostname", "operator": "In", "values": ["worker1"]}
                ]
              }
            ]
          }
        }
      },
      "status": {"phase": "Bound"}
    }
  ]
}`,
					},
				},
			},
		},
	}

	clusterScope := &scope.ClusterScope{
		Cluster:    cluster,
		SSHManager: manager,
	}

	err := DeleteNode(clusterScope, "worker1")
	if err == nil {
		t.Fatal("DeleteNode() error = nil, want local-path block")
	}
	if !strings.Contains(err.Error(), "local-path") || !strings.Contains(err.Error(), "rbd-system/mysql-data") {
		t.Fatalf("DeleteNode() error = %v, want local-path pvc details", err)
	}
	if len(manager.connectCalls) != 1 || manager.connectCalls[0] != "master1" {
		t.Fatalf("connectCalls = %v, want only master1 before blocking", manager.connectCalls)
	}
}
