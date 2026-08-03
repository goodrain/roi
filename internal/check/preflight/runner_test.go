package preflight

import (
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/rainbond/rainbond-offline-installer/pkg/options"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

type fakeValidator struct {
	name  string
	order *[]string
}

func (f fakeValidator) Name() string { return f.name }

func (f fakeValidator) Validate(report *Report) error {
	*f.order = append(*f.order, "validate:"+f.name)
	return nil
}

type fakeRemediator struct {
	name  string
	order *[]string
}

func (f fakeRemediator) Name() string { return f.name }

func (f fakeRemediator) Remediate(report *Report) error {
	*f.order = append(*f.order, "remediate:"+f.name)
	return nil
}

type fakeVerifier struct {
	name  string
	order *[]string
}

func (f fakeVerifier) Name() string { return f.name }

func (f fakeVerifier) Verify(report *Report) error {
	*f.order = append(*f.order, "verify:"+f.name)
	return nil
}

func TestRunnerRunExecutesValidateRemediateVerifyInOrder(t *testing.T) {
	order := make([]string, 0, 3)
	runner := &Runner{
		validators: []Validator{
			fakeValidator{name: "config", order: &order},
		},
		remediators: []Remediator{
			fakeRemediator{name: "sysctl", order: &order},
		},
		verifiers: []Verifier{
			fakeVerifier{name: "sysctl", order: &order},
		},
	}

	report, err := runner.Run()
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if report == nil {
		t.Fatal("Run() report = nil")
	}

	want := []string{"validate:config", "remediate:sysctl", "verify:sysctl"}
	if len(order) != len(want) {
		t.Fatalf("Run() order length = %d, want %d (%v)", len(order), len(want), order)
	}

	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("Run() order[%d] = %q, want %q (full=%v)", i, order[i], want[i], order)
		}
	}
}

func TestNewRunnerPropagatesMultiArchToHostValidator(t *testing.T) {
	runner := NewRunner(&scope.ClusterScope{
		Cluster: &v1alpha1.Cluster{},
		Options: &options.InstallOptions{MultiArch: true},
	})

	if len(runner.validators) < 2 {
		t.Fatalf("validators = %d, want config and host validators", len(runner.validators))
	}
	hostValidator, ok := runner.validators[1].(*HostValidator)
	if !ok {
		t.Fatalf("validators[1] = %T, want *HostValidator", runner.validators[1])
	}
	if !hostValidator.multiArch {
		t.Fatal("HostValidator.multiArch = false, want true")
	}
}
