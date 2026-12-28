package commands

import (
	"github.com/spf13/cobra"

	"github.com/shipyard/shipyard-cli/commands/env"
	"github.com/shipyard/shipyard-cli/pkg/client"
)

func NewTestCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Test how an environment's services behave",
	}
	cmd.AddCommand(env.NewTestOverlayHeadersCmd(c))
	return cmd
}
