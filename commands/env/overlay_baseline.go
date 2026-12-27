package env

import (
	"github.com/spf13/cobra"

	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/completion"
	"github.com/shipyard/shipyard-cli/pkg/overlay"
)

func NewGetOverlayBaselineCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "overlay-baseline [environment ID]",
		Short: "Get the commits that the shared baseline runs, and which pull requests use it",
		Example: `  # Get what the baselines of environment ID 12345 run, and how far behind they are:
  shipyard get overlay-baseline 12345`,
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errNoEnvironment
			}
			status, body, err := overlay.GetBaseline(c, args[0])
			if err != nil {
				return overlayError(err)
			}
			return printOverlay(cmd, status.String(), body)
		},
		ValidArgsFunction: completion.New(c).EnvironmentUUIDs,
	}
	cmd.Flags().Bool("json", false, "JSON output")
	return cmd
}

func newRebuildOverlayBaselineCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "overlay-baseline [environment ID]",
		Short: "Refresh the shared baseline, or move a pull request to the newest one",
		Long: `With a base environment's ID: make a baseline of the newest commits. The base environment is built first
if it's behind. Pull requests that run keep their baseline until their next build.

With a pull request's ID: rebuild it at the commit it has, to use the newest baseline.`,
		Example: `  # Refresh the baseline of base environment 67890:
  shipyard rebuild overlay-baseline 67890`,
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errNoEnvironment
			}
			result, body, err := overlay.RefreshBaseline(c, args[0])
			if err != nil {
				return overlayError(err)
			}
			return printOverlay(cmd, result.String(), body)
		},
		ValidArgsFunction: completion.New(c).EnvironmentUUIDs,
	}
	cmd.Flags().Bool("json", false, "JSON output")
	return cmd
}
