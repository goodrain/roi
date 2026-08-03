package architecture

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	t.Parallel()

	for input, want := range map[string]string{
		"x86_64":  "amd64",
		"amd64":   "amd64",
		"aarch64": "arm64",
		"arm64":   "arm64",
	} {
		input, want := input, want
		t.Run(input, func(t *testing.T) {
			t.Parallel()
			got, err := Normalize(input)
			if err != nil {
				t.Fatalf("Normalize(%q) error = %v", input, err)
			}
			if got != want {
				t.Fatalf("Normalize(%q) = %q, want %q", input, got, want)
			}
		})
	}

	if _, err := Normalize("ppc64le"); err == nil {
		t.Fatal("Normalize(ppc64le) error = nil, want unsupported architecture error")
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		facts     []NodeFact
		multiArch bool
		wantCode  string
	}{
		{
			name: "single architecture without flag",
			facts: []NodeFact{
				{Name: "server-1", Arch: "amd64", Server: true},
				{Name: "worker-1", Arch: "amd64"},
			},
		},
		{
			name: "mixed workers without flag",
			facts: []NodeFact{
				{Name: "server-1", Arch: "amd64", Server: true},
				{Name: "worker-arm", Arch: "arm64"},
			},
			wantCode: CodeMixedWithoutMultiArch,
		},
		{
			name: "mixed workers with flag",
			facts: []NodeFact{
				{Name: "server-1", Arch: "amd64", Server: true},
				{Name: "worker-amd", Arch: "amd64"},
				{Name: "worker-arm", Arch: "arm64"},
			},
			multiArch: true,
		},
		{
			name: "arm server with mixed workers",
			facts: []NodeFact{
				{Name: "server-1", Arch: "arm64", Server: true},
				{Name: "worker-amd", Arch: "amd64"},
			},
			multiArch: true,
		},
		{
			name: "mixed servers with flag",
			facts: []NodeFact{
				{Name: "master-amd", Arch: "amd64", Server: true},
				{Name: "etcd-arm", Arch: "arm64", Server: true},
				{Name: "worker-arm", Arch: "arm64"},
			},
			multiArch: true,
			wantCode:  CodeServerMismatch,
		},
		{
			name: "worker role does not override server membership",
			facts: []NodeFact{
				{Name: "master-worker", Arch: "arm64", Server: true},
				{Name: "etcd-amd", Arch: "amd64", Server: true},
			},
			multiArch: true,
			wantCode:  CodeServerMismatch,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := Validate(tt.facts, tt.multiArch)
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() error = nil, want code %s", tt.wantCode)
			}
			var policyErr *PolicyError
			if !errors.As(err, &policyErr) {
				t.Fatalf("Validate() error type = %T, want *PolicyError", err)
			}
			if policyErr.Code != tt.wantCode {
				t.Fatalf("Validate() code = %q, want %q", policyErr.Code, tt.wantCode)
			}
			if !strings.Contains(policyErr.Error(), "amd64") || !strings.Contains(policyErr.Error(), "arm64") {
				t.Fatalf("Validate() error = %q, want grouped architectures", policyErr.Error())
			}
		})
	}
}

func TestValidateBootstrap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arch      string
		multiArch bool
		wantCode  string
	}{
		{
			name: "amd64 bootstrap without multiarch",
			arch: "amd64",
		},
		{
			name:      "arm64 bootstrap with multiarch",
			arch:      "aarch64",
			multiArch: true,
		},
		{
			name:      "amd64 bootstrap with multiarch",
			arch:      "x86_64",
			multiArch: true,
			wantCode:  CodeBootstrapRequiresARM64,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateBootstrap("server-1", tt.arch, tt.multiArch)
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("ValidateBootstrap() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateBootstrap() error = nil, want code %s", tt.wantCode)
			}
			var policyErr *PolicyError
			if !errors.As(err, &policyErr) {
				t.Fatalf("ValidateBootstrap() error type = %T, want *PolicyError", err)
			}
			if policyErr.Code != tt.wantCode {
				t.Fatalf("ValidateBootstrap() code = %q, want %q", policyErr.Code, tt.wantCode)
			}
			if !strings.Contains(policyErr.Error(), "server-1") || !strings.Contains(policyErr.Error(), "amd64") {
				t.Fatalf("ValidateBootstrap() error = %q, want node and architecture", policyErr.Error())
			}
		})
	}
}
