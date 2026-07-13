package roi

import (
	"context"
	"fmt"
	"os"
	"strings"

	configrecover "github.com/rainbond/rainbond-offline-installer/pkg/config/recover"
	"github.com/rainbond/rainbond-offline-installer/pkg/config/v1alpha1"
	"github.com/spf13/cobra"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

const defaultRecoverConfigKubeconfig = "/etc/rancher/rke2/rke2.yaml"

type recoverConfigOptions struct {
	KubeconfigPath string
	OutputPath     string
	SSHUser        string
	Overwrite      bool
}

var recoverConfigBuild = buildRecoverConfigFromKubeconfig

// NewRecoverConfigCommand creates the 'recover-config' command.
func NewRecoverConfigCommand() *cobra.Command {
	opts := recoverConfigOptions{
		KubeconfigPath: defaultRecoverConfigKubeconfig,
		OutputPath:     "cluster.yaml",
		SSHUser:        "root",
	}

	cmd := &cobra.Command{
		Use:          "recover-config",
		Short:        "Recover cluster.yaml from an existing ROI-installed cluster",
		SilenceUsage: true,
		Long: `Recover cluster.yaml from an existing ROI-installed cluster.

Run this command on an RKE2 server/master node when the original cluster.yaml
has been lost. The command reads the local RKE2 kubeconfig, inspects live
Kubernetes resources, and writes a cluster.yaml draft.

Fields that cannot be recovered from Kubernetes, such as SSH passwords, are
written as placeholders and must be reviewed before reuse.`,
		Example: `  roi recover-config
  roi recover-config -o cluster.yaml --overwrite
  roi recover-config --kubeconfig /etc/rancher/rke2/rke2.yaml --user root`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRecoverConfigWithContext(cmd.Context(), opts)
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&opts.KubeconfigPath, "kubeconfig", opts.KubeconfigPath, "Path to RKE2 kubeconfig")
	cmd.Flags().StringVarP(&opts.OutputPath, "output", "o", opts.OutputPath, "Path to write recovered cluster configuration")
	cmd.Flags().StringVar(&opts.SSHUser, "user", opts.SSHUser, "SSH user to place in recovered hosts")
	cmd.Flags().BoolVar(&opts.Overwrite, "overwrite", false, "Overwrite output file if it already exists")

	return cmd
}

func runRecoverConfig(opts recoverConfigOptions) error {
	return runRecoverConfigWithContext(context.Background(), opts)
}

func runRecoverConfigWithContext(ctx context.Context, opts recoverConfigOptions) error {
	outputPath := strings.TrimSpace(opts.OutputPath)
	if outputPath == "" {
		return fmt.Errorf("output path is required")
	}
	if !opts.Overwrite {
		if _, err := os.Stat(outputPath); err == nil {
			return fmt.Errorf("output file %s already exists; use --overwrite to replace it", outputPath)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("failed to inspect output file %s: %w", outputPath, err)
		}
	}

	result, err := recoverConfigBuild(ctx, strings.TrimSpace(opts.KubeconfigPath), strings.TrimSpace(opts.SSHUser))
	if err != nil {
		return err
	}
	if result == nil || result.Cluster == nil {
		return fmt.Errorf("recovered cluster configuration is empty")
	}

	data, err := v1alpha1.MarshalYAML(result.Cluster)
	if err != nil {
		return fmt.Errorf("failed to marshal recovered cluster configuration: %w", err)
	}
	if err := os.WriteFile(outputPath, data, 0644); err != nil {
		return fmt.Errorf("failed to write recovered cluster configuration to %s: %w", outputPath, err)
	}

	fmt.Printf("✓ Recovered cluster configuration written to %s\n", outputPath)
	for _, warning := range result.Warnings {
		fmt.Printf("⚠️  %s\n", warning)
	}
	return nil
}

func buildRecoverConfigFromKubeconfig(ctx context.Context, kubeconfigPath, sshUser string) (*configrecover.Result, error) {
	if strings.TrimSpace(kubeconfigPath) == "" {
		kubeconfigPath = defaultRecoverConfigKubeconfig
	}

	config, err := clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load kubeconfig %s: %w", kubeconfigPath, err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create Kubernetes client: %w", err)
	}

	return configrecover.BuildCluster(ctx, configrecover.NewKubernetesReader(client), configrecover.Options{SSHUser: sshUser})
}
