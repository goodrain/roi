// Package fiobinary supplies the verified Linux fio executables embedded in ROI.
package fiobinary

import (
	"crypto/sha256"
	"embed"
	"fmt"
)

//go:embed fio-amd64 fio-arm64
var binaries embed.FS

// Binary selects by target-node architecture and checks the pinned artifact hash.
func Binary(arch string) ([]byte, string, error) {
	var digest string
	switch arch {
	case "amd64":
		digest = "ec5fa6edc5c2eda2c1c7942aa6b4100362ecb771278e8b1d7e15949599c0b9e3"
	case "arm64":
		digest = "21c5d2c41b9e8f800b0d7a446deef6fcff758bad18ae71b419772cda52870902"
	default:
		return nil, "", fmt.Errorf("unsupported fio architecture %q", arch)
	}
	data, err := binaries.ReadFile("fio-" + arch)
	if err != nil {
		return nil, "", err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, "", fmt.Errorf("embedded fio %s checksum mismatch", arch)
	}
	return data, digest, nil
}
