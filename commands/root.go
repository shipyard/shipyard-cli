package commands

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"k8s.io/client-go/util/homedir"

	"github.com/shipyard/shipyard-cli/commands/app"
	"github.com/shipyard/shipyard-cli/commands/env"
	"github.com/shipyard/shipyard-cli/commands/k8s"
	"github.com/shipyard/shipyard-cli/commands/telepresence"
	"github.com/shipyard/shipyard-cli/commands/volumes"
	"github.com/shipyard/shipyard-cli/config"
	"github.com/shipyard/shipyard-cli/constants"
	"github.com/shipyard/shipyard-cli/logging"
	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/requests"
	"github.com/shipyard/shipyard-cli/version"
)

var rootCmd = &cobra.Command{
	Use:           "shipyard",
	Short:         "the CLI",
	Long:          `A tool to manage Ephemeral Environments on the Shipyard platform`,
	Version:       fmt.Sprintf("%s (Git Commit %s)", version.Version, version.GitCommit),
	SilenceErrors: true,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		// mode hasn't read its flags or the config yet, and verbose and update_check
		// come from those. The command it runs does this instead.
		if cmd.Name() == "mode" {
			return
		}
		logStartup()
		startUpdateCheck(cmd)
	},
}

func logStartup() {
	logging.Register()
	log.Println("Git commit:", version.GitCommit)
	log.Println("Current config file:", viper.ConfigFileUsed())
}

// initViper reads SHIPYARD_* environment variables and sets defaults. Tests
// that call viper.Reset call it again, or later tests stop seeing the env.
func initViper() {
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.SetEnvPrefix("shipyard")
	viper.AutomaticEnv()
	viper.SetDefault("update_check", true)
}

var (
	cfgFile        string
	errConfigParse = errors.New("failed to parse the config file, check YAML for syntax errors")
)

func Execute() {
	err := rootCmd.Execute()
	if err != nil {
		red := color.New(color.FgHiRed)
		_, _ = red.Fprintf(os.Stderr, "Command error: %s\n", err)
	}
	// After the command's own output, including its error, as gh does.
	showUpdateNotice()
	if err != nil {
		os.Exit(1)
	}
}

func init() {
	initViper()
	cobra.OnInitialize(initConfig)

	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default is $HOME/.shipyard/config.yaml)")

	rootCmd.PersistentFlags().BoolP("verbose", "v", false, "verbose output")
	_ = viper.BindPFlag("verbose", rootCmd.PersistentFlags().Lookup("verbose"))

	rootCmd.PersistentFlags().String("org", "", "Org of environment (default org if unspecified)")
	_ = viper.BindPFlag("org", rootCmd.PersistentFlags().Lookup("org"))

	setupCommands()
}

func setupCommands() {
	requester := requests.New()
	orgLookupFn := func() string {
		return viper.GetString("org")
	}
	c := client.New(requester, orgLookupFn)

	// Create separate client for MCP with "mcp" user agent
	mcpRequester := requests.NewWithUserAgent("mcp")
	mcpClient := client.New(mcpRequester, orgLookupFn)
	rootCmd.AddCommand(NewLoginCmd())
	rootCmd.AddCommand(NewAPICmd(c))
	rootCmd.AddCommand(NewGetCmd(c))
	rootCmd.AddCommand(NewSetCmd(c))
	rootCmd.AddCommand(NewTestCmd(c))
	rootCmd.AddCommand(NewUpgradeCmd())
	rootCmd.AddCommand(NewModeCmd())
	rootCmd.AddCommand(app.NewAddCmd(c))
	rootCmd.AddCommand(volumes.NewResetCmd(c))
	rootCmd.AddCommand(volumes.NewCreateCmd(c))
	rootCmd.AddCommand(volumes.NewUploadCmd(c))
	rootCmd.AddCommand(volumes.NewLoadCmd(c))

	rootCmd.AddGroup(&cobra.Group{ID: constants.GroupEnvironments, Title: "Environments"})
	rootCmd.AddCommand(env.NewCancelCmd(c))
	rootCmd.AddCommand(env.NewDetachedCmd(c))
	rootCmd.AddCommand(env.NewRebuildCmd(c))
	rootCmd.AddCommand(env.NewRestartCmd(c))
	rootCmd.AddCommand(env.NewReviveCmd(c))
	rootCmd.AddCommand(env.NewStopCmd(c))
	rootCmd.AddCommand(env.NewVisitCmd(c))

	rootCmd.AddCommand(k8s.NewExecCmd(c))
	rootCmd.AddCommand(k8s.NewLogsCmd(c))
	rootCmd.AddCommand(k8s.NewPortForwardCmd(c))
	rootCmd.AddCommand(telepresence.NewTelepresenceCmd(c))
	rootCmd.AddCommand(NewMCPCmd(mcpClient))
}

// envOnlyAnnotation marks a command configured from the environment only: no
// config file is read, or created.
const envOnlyAnnotation = "shipyard.env-only"

func initConfig() {
	cmd, _, err := rootCmd.Find(os.Args[1:])
	if err == nil && cmd.Annotations[envOnlyAnnotation] == "true" {
		return
	}
	// Flags after the mode aren't parsed yet, so a --config among them isn't known
	// either: the config waits for mode, or for the command it runs.
	if err == nil && cmd.Name() == "mode" && modeProfile == "" {
		return
	}
	if err == nil && cmd.Annotations[constants.NoDefaultConfigAnnotation] == "true" {
		loadExistingConfig()
	} else {
		loadConfig()
	}
	if modeProfile != "" {
		applyModeProfile()
	}
}

func loadConfig() {
	if cfgFile != "" {
		viper.SetConfigFile(cfgFile)
		if err := viper.ReadInConfig(); err != nil {
			if errors.As(err, &viper.ConfigParseError{}) {
				fail("Init", errConfigParse)
			}
			fail("Init", err)
		}
		return
	}

	home := homedir.HomeDir()
	if home == "" {
		fail("Init", errors.New("home directory not found"))
	}

	viper.AddConfigPath(filepath.Join(home, ".shipyard"))
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")

	if err := viper.ReadInConfig(); err != nil {
		if errors.As(err, &viper.ConfigFileNotFoundError{}) {
			// Create an empty config for the user.
			path, err := config.CreateDefaultConfig(home)
			if err != nil {
				fail("Init", err)
			}
			// Stderr, not stdout: on a first run `shipyard mcp serve` would
			// otherwise open its JSON-RPC stream with this line and the client
			// would fail to parse the initialize response.
			_, _ = fmt.Fprintln(os.Stderr, "Creating a default config.yaml in $HOME/.shipyard")
			// Load the new file so config.Save can write to it in this same
			// run: without this, ConfigFileUsed stays empty and `shipyard login`
			// fails on the first run after the config is deleted.
			viper.SetConfigFile(path)
			if err := viper.ReadInConfig(); err != nil {
				fail("Init", err)
			}
			return
		} else if errors.As(err, &viper.ConfigParseError{}) {
			fail("Init", errConfigParse)
		} else {
			fail("Init", err)
		}
	}
}

// loadExistingConfig reads the config file given with --config, or the
// default one if it exists, and never creates one.
func loadExistingConfig() {
	path := cfgFile
	if path == "" {
		home := homedir.HomeDir()
		if home == "" {
			fail("Init", errors.New("home directory not found"))
		}
		path = filepath.Join(home, ".shipyard", "config.yaml")
	}
	if _, err := os.Stat(path); err != nil {
		fail("Init", fmt.Errorf("config file %s not found (run `shipyard telepresence connect` again): %w", path, err))
	}
	viper.SetConfigFile(path)
	if err := viper.ReadInConfig(); err != nil {
		if errors.As(err, &viper.ConfigParseError{}) {
			fail("Init", errConfigParse)
		}
		fail("Init", err)
	}
}

func fail(kind string, err error) {
	red := color.New(color.FgHiRed)
	_, _ = red.Fprintf(os.Stderr, "%s error: %s\n", kind, err)
	os.Exit(1)
}
