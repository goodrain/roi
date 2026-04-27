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
