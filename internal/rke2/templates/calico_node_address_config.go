package templates

// CalicoNodeAddressConfig is the HelmChartConfig for the RKE2 Calico
// chart. It prevents Calico from selecting a different host interface than the
// address Kubernetes registered as the node's InternalIP.
// Explicitly disable the chart's firstFound default when Helm merges values.
const CalicoNodeAddressConfig = `apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: rke2-calico
  namespace: kube-system
spec:
  valuesContent: |-
    installation:
      calicoNetwork:
        nodeAddressAutodetectionV4:
          firstFound: false
          kubernetes: NodeInternalIP
`
