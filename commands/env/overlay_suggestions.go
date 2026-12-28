package env

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/completion"
	"github.com/shipyard/shipyard-cli/pkg/display"
	"github.com/shipyard/shipyard-cli/pkg/overlay"
)

func NewGetOverlaySuggestionsCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "overlay-suggestions [environment ID]",
		Short: "Get how many services pull requests run, and what would make it fewer",
		Example: `  # Get the size of the pull requests of environment ID 67890, and what Shipyard suggests:
  shipyard get overlay-suggestions 67890`,
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errNoEnvironment
			}
			report, body, err := overlay.GetSuggestions(c, args[0])
			if err != nil {
				return overlayError(err)
			}
			return printOverlay(cmd, report.String(), body)
		},
		ValidArgsFunction: completion.New(c).EnvironmentUUIDs,
	}
	cmd.Flags().Bool("json", false, "JSON output")
	return cmd
}

func NewSetOverlaySuggestionCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "overlay-suggestion [environment ID]",
		Short: "Approve one of the overlay suggestions, or take that back",
		Long: `Answer one of the suggestions of "shipyard get overlay-suggestions", for every pull request.
The environment is a base environment. It applies from each pull request's next build.`,
		Example: `  # The services api and jobs don't need the folder docs:
  shipyard set overlay-suggestion 67890 --folder owner/repo:docs --service api --service jobs

  # Don't suggest that folder again:
  shipyard set overlay-suggestion 67890 --folder owner/repo:docs --dismiss

  # A copy of redis is only needed with worker:
  shipyard set overlay-suggestion 67890 --store owner/repo:redis --service worker

  # Take it back:
  shipyard set overlay-suggestion 67890 --store owner/repo:redis --withdraw`,
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errNoEnvironment
			}
			decision, err := overlayDecision(cmd)
			if err != nil {
				return err
			}
			if err := overlay.Decide(c, args[0], decision); err != nil {
				return overlayError(err)
			}
			display.Print(decision.String())
			return nil
		},
		ValidArgsFunction: completion.New(c).EnvironmentUUIDs,
	}
	f := cmd.Flags()
	f.String("store", "", "The data store of the suggestion, as owner/repo:service")
	f.String("folder", "", "The folder of the suggestion, as owner/repo:folder")
	f.StringArray("service", nil, "A service that the suggestion names, as service or owner/repo:service (repeatable)")
	f.Bool("dismiss", false, "Don't suggest this folder again")
	f.Bool("withdraw", false, "Take an approval back")
	cmd.MarkFlagsMutuallyExclusive("store", "folder")
	cmd.MarkFlagsOneRequired("store", "folder")
	cmd.MarkFlagsMutuallyExclusive("dismiss", "withdraw")
	return cmd
}

func overlayDecision(cmd *cobra.Command) (overlay.Decision, error) {
	f := cmd.Flags()
	store, _ := f.GetString("store")
	folder, _ := f.GetString("folder")
	repo, name, ok := strings.Cut(store+folder, ":")
	if !ok || repo == "" || name == "" {
		return overlay.Decision{}, errors.New("use owner/repo:name for the store or the folder")
	}
	d := overlay.Decision{Action: "approve", Repo: repo}
	if store != "" {
		d.Store = name
	} else {
		d.Folder = name
	}
	d.Services, _ = f.GetStringArray("service")
	for _, action := range []string{"dismiss", "withdraw"} {
		if on, _ := f.GetBool(action); on {
			d.Action = action
		}
	}
	return d, nil
}

func NewTestOverlayHeadersCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "overlay-headers [environment ID]",
		Short: "Send the baseline test requests, to see which services pass the baggage header on",
		Long: `Sends the shared baseline a GET request for each path, to see which services pass the baggage header on.
The environment is a base environment. "shipyard get overlay" shows the results within a minute.`,
		Example: `  # Send the test requests of the settings:
  shipyard test overlay-headers 67890

  # Try other paths, without saving them:
  shipyard test overlay-headers 67890 --path /products --path /cart`,
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errNoEnvironment
			}
			paths, _ := cmd.Flags().GetStringArray("path")
			if _, err := overlay.TestHeaders(c, args[0], paths); err != nil {
				return overlayError(err)
			}
			display.Println("Sent. \"shipyard get overlay\" shows the results within a minute.")
			return nil
		},
		ValidArgsFunction: completion.New(c).EnvironmentUUIDs,
	}
	cmd.Flags().StringArray("path", nil, "A path to request instead of the saved ones, such as /cart (repeatable)")
	return cmd
}
