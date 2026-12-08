package services

import (
	"fmt"
	"os"

	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/shipyard/shipyard-cli/pkg/display"
	"github.com/shipyard/shipyard-cli/pkg/k8s"
)

func NewGetServicesCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "services",
		Short: "Get services in an environment",
		Long: `List an environment's services and their ports: a Compose app's services, or a Helm
chart app's workloads, plus the backing services Shipyard runs for either (the AWS
emulator, preview databases), marked "backing". exec, logs and port-forward take
any of these names. Listing workloads and backing services needs port forwarding
enabled for the environment; without it a Compose app lists its services alone.`,
		Example: `  # Get all services for environment ID 12345
  shipyard get services --env 12345`,
		SilenceUsage: true,
		PreRun: func(cmd *cobra.Command, args []string) {
			_ = viper.BindPFlag("env", cmd.Flags().Lookup("env"))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return handleGetServicesCmd(c)
		},
	}

	cmd.Flags().String("env", "", "environment ID")
	_ = cmd.MarkFlagRequired("env")

	return cmd
}

func handleGetServicesCmd(c client.Client) error {
	id := viper.GetString("env")

	// Start spinner
	spinner := display.NewSpinner("Fetching info please standby...")
	spinner.Start()

	svcs, err := k8s.ListServices(c, id)

	// Stop spinner immediately after API call
	spinner.Stop()

	if err != nil {
		return fmt.Errorf("failed to get services for environment %s: %w", id, err)
	}

	var data [][]string
	for _, s := range svcs {
		var ports string
		if len(s.Ports) > 0 {
			ports = fmt.Sprintf("%s", s.Ports)
		}

		kind := s.Kind
		if s.Backing {
			kind = "backing"
		}

		data = append(data, []string{
			display.FormatColoredAppName(s.Name),
			kind,
			ports,
			display.FormatClickableURL(s.URL),
		})
	}

	columns := []string{"Services", "Kind", "Ports", "URL"}
	display.RenderTable(os.Stdout, columns, data)
	return nil
}
