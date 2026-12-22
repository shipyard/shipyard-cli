package k8s

import (
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/shipyard/shipyard-cli/constants"
	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/k8s"
)

func NewExecCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "exec",
		GroupID: constants.GroupEnvironments,
		Short:   "Execute a command in a service in an environment",
		Long: `Execute any command with any arguments and flags in a given service.
You can also run interactive commands, like shells, without passing anything special to exec.
Piped or redirected input goes to the command without a terminal, as with kubectl exec -i:
the command reads it to the end, and shipyard exits with the command's exit code.

The session keeps the environment from being stopped as idle only while you type in it, for up to 12 hours.

Pass any command arguments after a double slash.

shipyard exec --env 123 --service web -- ls -l -a
shipyard exec --env 123 --service web -- bash
shipyard exec --env 123 --service db -- psql < dump.sql

The service is a Compose service, a Helm chart workload (its full name, or the
part after the release prefix, such as "web" for "myrelease-web"), or a backing
service: aws-emulator, preview-postgres or preview-mysql. 'shipyard get services'
lists them; services that share a name are listed by kind-qualified names, such as
deployment/cache or backing/preview-postgres.`,
		SilenceUsage: true,
		PreRun: func(cmd *cobra.Command, args []string) {
			_ = viper.BindPFlag("service", cmd.Flags().Lookup("service"))
			_ = viper.BindPFlag("env", cmd.Flags().Lookup("env"))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return handleExecCmd(c, args)
		},
	}

	cmd.Flags().String("service", "", "Service name")
	_ = cmd.MarkFlagRequired("service")

	cmd.Flags().String("env", "", "Environment ID")
	_ = cmd.MarkFlagRequired("env")

	return cmd
}

func handleExecCmd(c client.Client, args []string) error {
	if len(args) == 0 {
		return errors.New("no command arguments provided")
	}

	serviceName := viper.GetString("service")
	id := viper.GetString("env")
	k, _, err := k8s.Open(c, id, serviceName)
	if err != nil {
		return err
	}

	var input k8s.InputActivity
	stop := k8s.StartInputHeartbeat(context.Background(), c, id, k8s.ActivitySourceExec, k8s.ActivityHeartbeatInterval, &input)
	err = k.Exec(args, &input)
	stop()

	// A piped command that exited non-zero: exit with its code, as a shell does.
	var exitErr *k8s.ExitError
	if errors.As(err, &exitErr) {
		os.Exit(exitErr.Code)
	}
	return err
}
