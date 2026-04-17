package packages

import "fmt"

const DefaultNFSProvisionerVersion = "4.0.18"

// GetNFSClientPackages returns the NFS provisioner Helm chart.
func GetNFSClientPackages(version string) []Package {
	if version == "" {
		version = DefaultNFSProvisionerVersion
	}

	return []Package{
		{
			Name:      fmt.Sprintf("nfs-subdir-external-provisioner-%s.tgz", version),
			Component: "storage",
			Version:   version,
			Arch:      "all",
			URLs: []string{
				fmt.Sprintf("https://chart.rainbond.com/charts/nfs-subdir-external-provisioner-%s.tgz", version),
			},
			LocalPath: fmt.Sprintf("nfs-subdir-external-provisioner-%s.tgz", version),
			Size:      13 * 1024,
			Required:  true,
		},
	}
}
