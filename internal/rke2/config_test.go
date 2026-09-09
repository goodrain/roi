package rke2

import (
	"strings"
	"testing"
)

func TestGenerateServerConfigIncludesEmbeddedRegistryWithoutSnapshotter(t *testing.T) {
	t.Parallel()

	out, err := GenerateServerConfig(NewDefaultServerConfig("token"))
	if err != nil {
		t.Fatalf("GenerateServerConfig() error = %v, want nil", err)
	}

	if strings.Contains(out, `snapshotter:`) {
		t.Fatalf("GenerateServerConfig() = %q, did not want snapshotter setting", out)
	}

	if !strings.Contains(out, `embedded-registry: true`) {
		t.Fatalf("GenerateServerConfig() = %q, want embedded registry enabled", out)
	}
	if !strings.Contains(out, `cni: "canal"`) {
		t.Fatalf("GenerateServerConfig() = %q, want default Canal CNI", out)
	}
}

func TestGenerateServerConfigIncludesConfiguredCNI(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultServerConfig("token")
	cfg.CNI = "calico"

	out, err := GenerateServerConfig(cfg)
	if err != nil {
		t.Fatalf("GenerateServerConfig() error = %v, want nil", err)
	}
	if !strings.Contains(out, `cni: "calico"`) {
		t.Fatalf("GenerateServerConfig() = %q, want Calico CNI", out)
	}
}

func TestGenerateServerConfigIncludesTLSSANs(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultServerConfig("token")
	cfg.TLSSans = []string{"rke2.internal.example", "10.0.0.100"}

	out, err := GenerateServerConfig(cfg)
	if err != nil {
		t.Fatalf("GenerateServerConfig() error = %v, want nil", err)
	}

	for _, want := range []string{
		"tls-san:",
		`  - "rke2.internal.example"`,
		`  - "10.0.0.100"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("GenerateServerConfig() = %q, want substring %q", out, want)
		}
	}
}

func TestGenerateServerConfigOmitsTLSSANsByDefault(t *testing.T) {
	t.Parallel()

	out, err := GenerateServerConfig(NewDefaultServerConfig("token"))
	if err != nil {
		t.Fatalf("GenerateServerConfig() error = %v, want nil", err)
	}
	if strings.Contains(out, "tls-san:") {
		t.Fatalf("GenerateServerConfig() = %q, did not want tls-san without registration address", out)
	}
}

func TestGenerateServerConfigIncludesRuntimeImage(t *testing.T) {
	t.Parallel()

	cfg := NewDefaultServerConfig("token")
	cfg.RuntimeImage = "docker.io/rancher/rke2-runtime:v1.30.4-rke2r1-bootstrap-amd64"
	out, err := GenerateServerConfig(cfg)
	if err != nil {
		t.Fatalf("GenerateServerConfig() error = %v, want nil", err)
	}
	if !strings.Contains(out, `runtime-image: "docker.io/rancher/rke2-runtime:v1.30.4-rke2r1-bootstrap-amd64"`) {
		t.Fatalf("GenerateServerConfig() = %q, want configured runtime image", out)
	}
}

func TestGenerateAgentConfigIncludesEmbeddedRegistryWithoutSnapshotter(t *testing.T) {
	t.Parallel()

	out, err := GenerateAgentConfig(NewDefaultAgentConfig("https://server:9345", "token"))
	if err != nil {
		t.Fatalf("GenerateAgentConfig() error = %v, want nil", err)
	}

	if strings.Contains(out, `snapshotter:`) {
		t.Fatalf("GenerateAgentConfig() = %q, did not want snapshotter setting", out)
	}

	if !strings.Contains(out, `embedded-registry: true`) {
		t.Fatalf("GenerateAgentConfig() = %q, want embedded registry enabled", out)
	}
}

func TestGenerateRainbondConfigSetsMaxPods(t *testing.T) {
	t.Parallel()

	out, err := GenerateRainbondConfig()
	if err != nil {
		t.Fatalf("GenerateRainbondConfig() error = %v, want nil", err)
	}

	if !strings.Contains(out, "kubelet-arg:\n  - \"max-pods=250\"") {
		t.Fatalf("GenerateRainbondConfig() = %q, want max-pods set to 250", out)
	}
}

func TestGenerateCalicoNodeAddressConfigUsesKubernetesInternalIP(t *testing.T) {
	t.Parallel()

	out := GenerateCalicoNodeAddressConfig()

	for _, want := range []string{
		"kind: HelmChartConfig",
		"name: rke2-calico",
		"namespace: kube-system",
		"nodeAddressAutodetectionV4:\n          firstFound: false\n          kubernetes: NodeInternalIP",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("GenerateCalicoNodeAddressConfig() = %q, want substring %q", out, want)
		}
	}
}

func TestGenerateRegistryConfigIncludesEmbeddedMirrorRegistries(t *testing.T) {
	t.Parallel()

	out, err := GenerateRegistryConfig(NewDefaultRegistryConfig())
	if err != nil {
		t.Fatalf("GenerateRegistryConfig() error = %v, want nil", err)
	}

	for _, want := range []string{
		`"goodrain.me":`,
		`- "http://goodrain.me"`,
		`"docker.io":`,
		`"registry.cn-hangzhou.aliyuncs.com":`,
		`username: "admin"`,
		`password: "admin1234"`,
		`insecure_skip_verify: true`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("GenerateRegistryConfig() = %q, want substring %q", out, want)
		}
	}
}
