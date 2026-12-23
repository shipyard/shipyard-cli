package hosted

import (
	"strings"
	"testing"
)

// Hosted tools never return a bypass_token (tools.NewHostedTool), so the
// server's instructions must not send the agent looking for one.
func TestInstructionsOmitBypassToken(t *testing.T) {
	for _, banned := range []string{"bypass", "shipyard_token", "put_env_vars"} {
		if strings.Contains(instructions, banned) {
			t.Errorf("hosted instructions mention %q", banned)
		}
	}
}
