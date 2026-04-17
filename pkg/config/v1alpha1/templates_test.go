package v1alpha1

import "testing"

func TestGenerateProductionTemplateUsesBuiltInRegistryDefaults(t *testing.T) {
	cluster := generateProductionTemplate()

	if cluster.Registry.External.Enabled {
		t.Fatal("expected production template to default to built-in registry")
	}

	if roles := cluster.GetHostRoles("master1"); contains(roles, "registry") {
		t.Fatalf("expected production template not to assign registry role, got %v", roles)
	}
}
