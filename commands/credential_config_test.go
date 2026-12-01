package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"

	"github.com/shipyard/shipyard-cli/commands/telepresence"
	"github.com/shipyard/shipyard-cli/constants"
	"github.com/shipyard/shipyard-cli/pkg/client"
)

// telepresence's daemon runs the credential plugin: it reads the config
// connect used and must never create a default one.
func TestCredentialPluginNeverCreatesTheConfig(t *testing.T) {
	cmd := telepresence.NewCredentialCmd(client.Client{})
	if cmd.Annotations[constants.NoDefaultConfigAnnotation] != "true" {
		t.Fatal("telepresence credential may create the default config")
	}

	t.Cleanup(viper.Reset)
	viper.Reset()
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".shipyard", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("api_token: config-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	original := cfgFile
	t.Cleanup(func() { cfgFile = original })
	cfgFile = ""

	loadExistingConfig()
	if got := viper.GetString("api_token"); got != "config-token" {
		t.Errorf("api_token %q, want the existing config's", got)
	}
	if viper.ConfigFileUsed() != path {
		t.Errorf("read %q, want %q", viper.ConfigFileUsed(), path)
	}
}
