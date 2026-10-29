package rke2

import "fmt"

// GenerateCalicoVersionConfig uses the bundled RKE2 chart. The Operator build
// determines the component versions; imagePath/imagePrefix select Rancher mirrors.
func GenerateCalicoVersionConfig(version string) (string, error) {
	registry, image, operator := "docker.io", "rancher/mirrored-calico-operator", "v1.34.3"
	switch version {
	case calicoDefaultVersion:
	case calicoLegacyVersion:
		operator = "v1.30.7"
	default:
		return "", fmt.Errorf("unsupported Calico version %q", version)
	}
	return fmt.Sprintf(`apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: rke2-calico
  namespace: kube-system
spec:
  valuesContent: |-
    tigeraOperator:
      registry: %s
      image: %s
      version: %s
    calicoctl:
      image: docker.io/rancher/mirrored-calico-ctl
      tag: %s
    kubeletVolumePluginPath: "None"
    installation:
      registry: docker.io/
      imagePath: rancher
      imagePrefix: mirrored-calico-
      calicoNetwork:
        nodeAddressAutodetectionV4:
          firstFound: false
          kubernetes: NodeInternalIP
`, registry, image, operator, version), nil
}

func (i *Installer) uploadCalicoVersionConfig(conn Connection) error {
	config, err := GenerateCalicoVersionConfig(i.calicoVersion)
	if err != nil {
		return err
	}
	if err := conn.WriteFile("/tmp/rke2-calico-config.yaml", config, 0644); err != nil {
		return err
	}
	if _, _, err := conn.RunCommand("mv /tmp/rke2-calico-config.yaml " + RKE2CalicoConfigFile); err != nil {
		return err
	}
	return nil
}
