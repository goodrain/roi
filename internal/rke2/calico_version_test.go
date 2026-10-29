package rke2

import (
	"errors"
	"strings"
	"testing"

	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

func TestResolveCalicoVersion(t *testing.T) {
	for _, tc := range []struct {
		name, state, workerArch, workerCPU, want string
		existingOnly, wantErr                    bool
	}{
		{name: "intel cluster", state: "new", workerArch: "x86_64", workerCPU: "vendor_id: GenuineIntel", want: "v3.28.1"},
		{name: "amd worker", state: "new", workerArch: "x86_64", workerCPU: "vendor_id: AuthenticAMD", want: "v3.28.1"},
		{name: "hygon worker selects entire cluster", state: "new", workerArch: "x86_64", workerCPU: "vendor_id: HygonGenuine", want: "v3.26.3"},
		{name: "arm worker", state: "new", workerArch: "aarch64", want: "v3.28.1"},
		{name: "retry retains legacy", state: "v3.26.3", workerArch: "x86_64", workerCPU: "vendor_id: GenuineIntel", want: "v3.26.3"},
		{name: "retry retains current", state: "v3.28.1", workerArch: "x86_64", workerCPU: "vendor_id: GenuineIntel", want: "v3.28.1"},
		{name: "existing bundled current is preserved", state: "existing", workerArch: "x86_64", workerCPU: "vendor_id: GenuineIntel", want: "v3.28.1"},
		{name: "existing bundled current blocks hygon", state: "existing", workerArch: "x86_64", workerCPU: "vendor_id: HygonGenuine", wantErr: true},
		{name: "hygon expansion blocked", state: "v3.28.1", workerArch: "x86_64", workerCPU: "vendor_id: HygonGenuine", existingOnly: true, wantErr: true},
		{name: "legacy expansion", state: "v3.26.3", workerArch: "x86_64", workerCPU: "vendor_id: HygonGenuine", existingOnly: true, want: "v3.26.3"},
		{name: "unknown vendor blocks", state: "new", workerArch: "x86_64", workerCPU: "model name: unknown", wantErr: true},
		{name: "invalid stored version", state: "v3.99.0", workerArch: "x86_64", workerCPU: "vendor_id: GenuineIntel", wantErr: true},
		{name: "expansion cannot initialize", state: "new", workerArch: "aarch64", existingOnly: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster := calicoTestCluster()
			state := tc.state
			if state == calicoDefaultVersion || state == calicoLegacyVersion {
				var err error
				state, err = GenerateCalicoVersionConfig(state)
				if err != nil {
					t.Fatal(err)
				}
			}
			conns := map[string]*scriptedConnection{
				"master": {responses: map[string][]scriptedResponse{
					"rke2-calico-config.yaml":              {{stdout: state}},
					"uname -m":                             {{stdout: "x86_64"}},
					"cat /proc/cpuinfo":                    {{stdout: "vendor_id: GenuineIntel"}},
					"get installations.operator.tigera.io": {{stdout: `{"status":{"calicoVersion":"v3.28.1"}}`}},
				}},
				"worker": {responses: map[string][]scriptedResponse{
					"uname -m":          {{stdout: tc.workerArch}},
					"cat /proc/cpuinfo": {{stdout: tc.workerCPU}},
				}},
			}
			got, err := resolveCalicoVersion(cluster, func(h *v1alpha1.HostConfig) (calicoCommandRunner, error) {
				conn, ok := conns[h.Name]
				if !ok {
					t.Fatalf("inspected non-Kubernetes host %s", h.Name)
				}
				return conn, nil
			}, tc.existingOnly)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got %q, %v; want %q error=%v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func calicoTestCluster() *v1alpha1.Cluster {
	return &v1alpha1.Cluster{
		Kubernetes: v1alpha1.KubernetesConfig{CNI: "calico"},
		Hosts:      []v1alpha1.HostConfig{{Name: "master"}, {Name: "worker"}, {Name: "nfs"}},
		RoleGroups: v1alpha1.RoleGroups{Master: []string{"master"}, Etcd: []string{"master"}, Worker: []string{"worker"}, NFSServer: []string{"nfs"}},
	}
}

func TestResolveCalicoVersionFailsOnInspectionError(t *testing.T) {
	_, err := resolveCalicoVersion(calicoTestCluster(), func(*v1alpha1.HostConfig) (calicoCommandRunner, error) {
		return nil, errors.New("connection failed")
	}, false)
	if err == nil {
		t.Fatal("expected inspection failure")
	}
}

func TestCalicoVersionConfigRendersWithBundledRKE2Chart(t *testing.T) {
	for _, version := range []string{"v3.26.3", "v3.28.1"} {
		t.Run(version, func(t *testing.T) {
			manifest, err := GenerateCalicoVersionConfig(version)
			if err != nil {
				t.Fatal(err)
			}
			var resource struct {
				Kind     string `yaml:"kind"`
				Metadata struct {
					Name string `yaml:"name"`
				} `yaml:"metadata"`
				Spec struct {
					ValuesContent string `yaml:"valuesContent"`
				} `yaml:"spec"`
			}
			if err := yaml.Unmarshal([]byte(manifest), &resource); err != nil {
				t.Fatal(err)
			}
			if resource.Kind != "HelmChartConfig" || resource.Metadata.Name != "rke2-calico" {
				t.Fatal("must configure the RKE2 managed chart")
			}
			chart, err := loader.Load("testdata/rke2-calico-v3.28.100.tgz")
			if err != nil {
				t.Fatal(err)
			}
			values, err := chartutil.ReadValues([]byte(resource.Spec.ValuesContent))
			if err != nil {
				t.Fatal(err)
			}
			// RKE2 injects this value into its bundled chart.
			values["global"] = map[string]interface{}{"clusterCIDRv4": "10.42.0.0/16"}
			vals, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "rke2-calico", Namespace: "kube-system", IsInstall: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			rendered, err := engine.Render(chart, vals)
			if err != nil {
				t.Fatal(err)
			}
			var text string
			for _, content := range rendered {
				text += content
			}
			operator := "docker.io/rancher/mirrored-calico-operator:v1.34.3"
			if version == "v3.26.3" {
				operator = "docker.io/rancher/mirrored-calico-operator:v1.30.7"
			}
			for _, want := range []string{operator, "kubernetes: NodeInternalIP", "encapsulation: VXLAN", "cidr: 10.42.0.0/16", "hostNetwork: true", "imagePath: rancher", "imagePrefix: mirrored-calico-", "kubeletVolumePluginPath: None", "ChecksumOffloadBroken=true"} {
				if !strings.Contains(text, want) {
					t.Fatalf("rendered chart missing %q", want)
				}
			}
		})
	}
}

func TestCalicoVersionConfigOnlyWrittenOnBootstrap(t *testing.T) {
	for _, bootstrap := range []bool{true, false} {
		conn := &scriptedConnection{host: "server"}
		i := NewInstaller("v1.30.4+rke2r1", "test")
		i.calicoVersion = "v3.26.3"
		if err := i.uploadBootstrapCalicoNodeAddressConfig(conn, bootstrap); err != nil {
			t.Fatal(err)
		}
		_, chartWritten := conn.writes["/tmp/rke2-calico-config.yaml"]
		if chartWritten != bootstrap {
			t.Fatalf("chart written=%v bootstrap=%v", chartWritten, bootstrap)
		}
		if bootstrap && len(conn.writes) != 1 {
			t.Fatal("only one HelmChartConfig should be written")
		}
	}
}

func TestReadCalicoStateHandlesExistingAddressOnlyConfig(t *testing.T) {
	for _, expected := range []string{"new", "existing"} {
		got, err := readCalicoState(calicoStateRunner{config: GenerateCalicoNodeAddressConfig(), state: expected})
		if err != nil || got != expected {
			t.Fatalf("got %q, %v; want %q", got, err, expected)
		}
	}
}

type calicoStateRunner struct{ config, state string }

func (r calicoStateRunner) RunCommand(cmd string) (string, string, error) {
	if cmd == calicoStateCommand {
		return r.config, "", nil
	}
	if cmd == calicoServerStateCommand {
		return r.state, "", nil
	}
	return "", "", errors.New("unexpected command")
}

func TestCalicoNonSelectedSkipsInspection(t *testing.T) {
	cluster := calicoTestCluster()
	cluster.Kubernetes.CNI = "canal"
	version, err := resolveCalicoVersion(cluster, func(*v1alpha1.HostConfig) (calicoCommandRunner, error) {
		t.Fatal("non-Calico installation inspected CPU")
		return nil, nil
	}, false)
	if err != nil || version != "" {
		t.Fatalf("got %q, %v", version, err)
	}
}

func TestCalicoResolvedVersionPropagatesWithoutUserYAML(t *testing.T) {
	cluster := calicoTestCluster()
	cluster.Kubernetes.ResolvedCalicoVersion = calicoLegacyVersion
	if NewService(cluster, "offline").installer.calicoVersion != calicoLegacyVersion {
		t.Fatal("new service lost cluster selection")
	}
	data, err := yaml.Marshal(cluster)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), calicoLegacyVersion) {
		t.Fatal("runtime version leaked into user config")
	}
}

func TestCalicoCPUReadErrorsAreNotNonHygon(t *testing.T) {
	for _, command := range []string{"uname -m", "cat /proc/cpuinfo"} {
		conn := &scriptedConnection{responses: map[string][]scriptedResponse{
			"uname -m":          {{stdout: "x86_64"}},
			"cat /proc/cpuinfo": {{stdout: "vendor_id: GenuineIntel"}},
		}}
		conn.responses[command] = []scriptedResponse{{err: errors.New("SSH failed")}}
		if _, err := isHygonNode(conn); err == nil {
			t.Fatalf("ignored failure of %s", command)
		}
	}
}
