package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

var kubectlGetPersistentVolumesJSONCmd = kubectlCommand("get pv -o json")

type localPathVolumeUsage struct {
	PersistentVolume      string
	PersistentVolumeClaim string
	StorageClass          string
	Phase                 string
}

type persistentVolumeList struct {
	Items []persistentVolume `json:"items"`
}

type persistentVolume struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		StorageClassName string `json:"storageClassName"`
		ClaimRef         *struct {
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		} `json:"claimRef"`
		NodeAffinity *struct {
			Required *struct {
				NodeSelectorTerms []struct {
					MatchExpressions []struct {
						Key      string   `json:"key"`
						Operator string   `json:"operator"`
						Values   []string `json:"values"`
					} `json:"matchExpressions"`
				} `json:"nodeSelectorTerms"`
			} `json:"required"`
		} `json:"nodeAffinity"`
	} `json:"spec"`
	Status struct {
		Phase string `json:"phase"`
	} `json:"status"`
}

func ensureNoLocalPathVolumesOnNode(conn scope.SSHConnection, nodeName string) error {
	usages, err := findNodeLocalPathVolumeUsages(conn, nodeName)
	if err != nil {
		return fmt.Errorf("failed to inspect local-path volumes for node %s: %w", nodeName, err)
	}
	if len(usages) == 0 {
		return nil
	}

	lines := make([]string, 0, len(usages)+1)
	lines = append(lines, fmt.Sprintf("cannot delete node %s: found local-path PVCs bound to this node", nodeName))
	for _, usage := range usages {
		lines = append(lines,
			fmt.Sprintf(" - %s (pv=%s, storageClass=%s, phase=%s)",
				usage.PersistentVolumeClaim,
				usage.PersistentVolume,
				usage.StorageClass,
				usage.Phase,
			),
		)
	}
	return errors.New(strings.Join(lines, "\n"))
}

func findNodeLocalPathVolumeUsages(conn scope.SSHConnection, nodeName string) ([]localPathVolumeUsage, error) {
	stdout, stderr, err := conn.RunCommand(kubectlGetPersistentVolumesJSONCmd)
	if err != nil {
		if strings.TrimSpace(stderr) != "" {
			return nil, errors.New(strings.TrimSpace(stderr))
		}
		return nil, err
	}

	var pvList persistentVolumeList
	if err := json.Unmarshal([]byte(stdout), &pvList); err != nil {
		return nil, fmt.Errorf("failed to parse pv list: %w", err)
	}

	usages := make([]localPathVolumeUsage, 0)
	for _, pv := range pvList.Items {
		if strings.TrimSpace(pv.Spec.StorageClassName) != "local-path" {
			continue
		}
		if pv.Spec.ClaimRef == nil {
			continue
		}
		if !persistentVolumeTargetsNode(pv, nodeName) {
			continue
		}

		usages = append(usages, localPathVolumeUsage{
			PersistentVolume:      pv.Metadata.Name,
			PersistentVolumeClaim: fmt.Sprintf("%s/%s", pv.Spec.ClaimRef.Namespace, pv.Spec.ClaimRef.Name),
			StorageClass:          pv.Spec.StorageClassName,
			Phase:                 pv.Status.Phase,
		})
	}

	return usages, nil
}

func persistentVolumeTargetsNode(pv persistentVolume, nodeName string) bool {
	if pv.Spec.NodeAffinity == nil || pv.Spec.NodeAffinity.Required == nil {
		return false
	}

	for _, term := range pv.Spec.NodeAffinity.Required.NodeSelectorTerms {
		for _, expr := range term.MatchExpressions {
			if expr.Key != "kubernetes.io/hostname" {
				continue
			}
			if expr.Operator != "" && expr.Operator != "In" {
				continue
			}
			for _, value := range expr.Values {
				if value == nodeName {
					return true
				}
			}
		}
	}

	return false
}
