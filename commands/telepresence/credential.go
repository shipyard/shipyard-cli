package telepresence

import (
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/shipyard/shipyard-cli/constants"
	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/k8s"
)

// NewCredentialCmd is the exec credential plugin the kubeconfig that
// `telepresence connect` writes runs (k8s.TelepresenceCredentialPlugin). It
// prints a fresh token for the environment as an ExecCredential. Tokens on
// current clusters expire after an hour, and telepresence runs this again
// when one does. Hidden: people don't run it themselves.
func NewCredentialCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:    "credential",
		Short:  "Print a Kubernetes exec credential for an environment",
		Hidden: true,
		// Run by telepresence's daemon: report a missing config, never create one
		Annotations:  map[string]string{constants.NoDefaultConfigAnnotation: "true"},
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Its own flag, not viper's "env" key: connect binds that one to
			// its flag, and only one command runs per process anyway.
			id, _ := cmd.Flags().GetString("env")
			if err := k8s.CheckPluginToken(); err != nil {
				return err
			}
			out, err := k8s.ExecCredential(c, id, time.Now())
			if err != nil {
				return fmt.Errorf("failed to get a token for environment %s: %w", id, err)
			}
			_, err = fmt.Fprintln(os.Stdout, string(out))
			return err
		},
	}
	cmd.Flags().String("env", "", "environment ID")
	_ = cmd.MarkFlagRequired("env")
	return cmd
}
