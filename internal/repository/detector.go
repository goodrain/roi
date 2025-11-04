package repository

import (
	"fmt"
	"strings"

	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

// DetectOS detects the operating system type and version
func DetectOS(conn scope.SSHConnection) (osType, osVersion string, err error) {
	stdout, _, err := conn.RunCommand("cat /etc/os-release")
	if err != nil {
		return "", "", fmt.Errorf("failed to read /etc/os-release: %w", err)
	}

	lines := strings.Split(stdout, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "ID=") {
			osType = strings.Trim(strings.TrimPrefix(line, "ID="), `"`)
		}

		if strings.HasPrefix(line, "VERSION_ID=") {
			osVersion = strings.Trim(strings.TrimPrefix(line, "VERSION_ID="), `"`)
		}
	}

	if osType == "" {
		return "", "", fmt.Errorf("could not determine OS type")
	}

	return osType, osVersion, nil
}
