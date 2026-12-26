package env

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/completion"
	"github.com/shipyard/shipyard-cli/pkg/display"
	"github.com/shipyard/shipyard-cli/pkg/overlay"
)

func NewGetOverlayCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "overlay [environment ID]",
		Short: "Get an environment's overlay settings, and what each of its services does",
		Example: `  # Get the overlay settings of environment ID 12345:
  shipyard get overlay 12345`,
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errNoEnvironment
			}
			settings, body, err := overlay.Get(c, args[0])
			if err != nil {
				return overlayError(err)
			}
			return printOverlay(cmd, settings.String(), body)
		},
		ValidArgsFunction: completion.New(c).EnvironmentUUIDs,
	}
	cmd.Flags().Bool("json", false, "JSON output")
	return cmd
}

func NewSetOverlayCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "overlay [environment ID]",
		Short: "Change an environment's overlay settings",
		Long: `Change which services a pull request runs itself, and which it uses from the shared baseline.
Only what you name changes, from the next build.

The environment is a pull request's. To change the settings of every pull request, use the base
environment's ID and --all-prs.`,
		Example: `  # See what the next build would run with its own redis, without saving:
  shipyard set overlay 12345 --service redis=copy --preview

  # Save it and rebuild:
  shipyard set overlay 12345 --service redis=copy --rebuild

  # Take the choice back:
  shipyard set overlay 12345 --service redis=default

  # Run every service in this pull request:
  shipyard set overlay 12345 --off --rebuild

  # Let every pull request use the baseline's databases and caches:
  shipyard set overlay 67890 --all-prs --share-data --migration-path db/migrate`,
		SilenceUsage: true,
		// Such as the false of --off false, which would otherwise count as --off
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errNoEnvironment
			}
			changes, err := overlayChanges(cmd)
			if err != nil {
				return err
			}
			if preview, _ := cmd.Flags().GetBool("preview"); preview {
				result, body, err := overlay.GetPreview(c, args[0], changes)
				if err != nil {
					return overlayError(err)
				}
				return printOverlay(cmd, result.String(), body)
			}
			for flag, name := range map[string]string{"rebuild": "rebuild", "all-prs": "all_prs"} {
				if on, _ := cmd.Flags().GetBool(flag); on {
					changes[name] = true
				}
			}
			result, body, err := overlay.Set(c, args[0], changes)
			if err != nil {
				return overlayError(err)
			}
			return printOverlay(cmd, result.String(), body)
		},
		ValidArgsFunction: completion.New(c).EnvironmentUUIDs,
	}

	f := cmd.Flags()
	f.StringArray("service", nil, "Choice for a service, as service=choice or owner/repo:service=choice: copy (always run its own), share, auto or default (repeatable)")
	f.Bool("off", false, "Run every service, sharing nothing")
	f.Bool("on", false, "Run only the services that are needed")
	f.Bool("separate-data", false, "Keep this pull request's databases, caches and queues separate")
	f.Bool("share-data", false, "With --all-prs: let pull requests use the baseline's databases and caches")
	f.StringArray("migration-path", nil, "With --all-prs: a folder with migrations (repeatable; replaces the saved ones)")
	f.Bool("all-prs", false, "Change a base environment's settings, which apply to every pull request")
	f.Bool("rebuild", false, "Rebuild the pull request with the change")
	f.Bool("preview", false, "Show what the pull request's next build would run, without saving")
	f.Bool("json", false, "JSON output")
	cmd.MarkFlagsMutuallyExclusive("on", "off")
	cmd.MarkFlagsMutuallyExclusive("preview", "rebuild")
	cmd.MarkFlagsMutuallyExclusive("preview", "all-prs")
	cmd.MarkFlagsMutuallyExclusive("all-prs", "rebuild")
	cmd.MarkFlagsMutuallyExclusive("all-prs", "separate-data")
	return cmd
}

func overlayChanges(cmd *cobra.Command) (map[string]any, error) {
	f := cmd.Flags()
	changes := map[string]any{}
	allPRs, _ := f.GetBool("all-prs")
	if !allPRs && (f.Changed("share-data") || f.Changed("migration-path")) {
		return nil, errors.New("--share-data and --migration-path apply to every pull request: add --all-prs and use the base environment's ID")
	}
	for flag, turnsOn := range map[string]bool{"on": true, "off": false} {
		if !f.Changed(flag) {
			continue
		}
		if value, _ := f.GetBool(flag); !value {
			turnsOn = !turnsOn
		}
		if allPRs {
			changes["enabled"] = turnsOn
		} else {
			changes["force_full"] = !turnsOn
		}
	}
	for flag, name := range map[string]string{"separate-data": "separate_data", "share-data": "share_data"} {
		if f.Changed(flag) {
			changes[name], _ = f.GetBool(flag)
		}
	}
	if f.Changed("migration-path") {
		changes["migration_paths"], _ = f.GetStringArray("migration-path")
	}
	services, _ := f.GetStringArray("service")
	choices := make([]overlay.Choice, len(services))
	for i, text := range services {
		choice, err := overlay.ParseChoice(text)
		if err != nil {
			return nil, err
		}
		choices[i] = choice
	}
	if len(choices) > 0 {
		changes["services"] = choices
	}
	if len(changes) == 0 {
		return nil, overlay.ErrNothingToChange
	}
	return changes, nil
}

func overlayError(err error) error {
	if text, ok := overlay.Refusal(err); ok {
		return errors.New(text)
	}
	return err
}

func printOverlay(cmd *cobra.Command, text string, body []byte) error {
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		display.Println(string(body))
		return nil
	}
	display.Print(text)
	return nil
}
