package commands

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/shipyard/shipyard-cli/commands/env"
	"github.com/shipyard/shipyard-cli/config"
	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/display"
)

func NewSetCmd(c client.Client) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Set a value in the default local config, or an environment's overlay settings",
	}

	cmd.AddCommand(NewSetOrgCmd())
	cmd.AddCommand(NewSetTokenCmd())
	cmd.AddCommand(env.NewSetOverlayCmd(c))
	cmd.AddCommand(env.NewSetOverlaySuggestionCmd(c))

	return cmd
}

func NewSetOrgCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "org",
		Aliases:      []string{"organization"},
		Short:        "Set the org in the config",
		SilenceUsage: true,
		Example:      `  shipyard set org myorg`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return fmt.Errorf("org not provided")
			}
			return setOrg(args[0])
		},
	}

	return cmd
}

func NewSetTokenCmd() *cobra.Command {
	var profile string

	cmd := &cobra.Command{
		Use:          "token",
		Short:        "Set the API token in the config",
		Long:         `Set the API token in the config by providing an argument, or interactively by running the command without arguments`,
		SilenceUsage: true,
		Example:      `  shipyard set token <token>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return setTokenInteractively(os.Stdin, profile)
			}
			return SetToken(args[0], profile)
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "Profile name to save token under (hidden)")
	_ = cmd.Flags().MarkHidden("profile")

	return cmd
}

func setOrg(name string) error {
	return config.Save(map[string]any{"org": name})
}

func setTokenInteractively(r io.Reader, profile string) error {
	display.Print("Your API token: ")

	var token string
	_, err := fmt.Fscanln(r, &token)
	if err != nil {
		return err
	}

	return SetToken(token, profile)
}

func SetToken(token string, profile string) error {
	values := map[string]any{"api_token": token}

	// If a profile is specified, save the token under that profile as well
	if profile != "" {
		profiles := viper.GetStringMap("profiles")
		if profiles == nil {
			profiles = make(map[string]interface{})
		}

		// Create or update the profile with the auth_token
		profileData := make(map[string]interface{})
		if existingProfile, exists := profiles[profile]; exists {
			if profileMap, ok := existingProfile.(map[string]interface{}); ok {
				profileData = profileMap
			}
		}
		profileData["auth_token"] = token
		profiles[profile] = profileData

		values["profiles"] = profiles
	}

	// Older versions persisted the --verbose flag into the file; clear it.
	values["verbose"] = false

	return config.Save(values)
}
