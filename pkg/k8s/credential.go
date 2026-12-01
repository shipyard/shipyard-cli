package k8s

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/viper"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientauthv1 "k8s.io/client-go/pkg/apis/clientauthentication/v1"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

// execCredentialAPIVersion is the client.authentication.k8s.io version the
// credential plugin speaks. v1 needs client-go 1.22+, which every telepresence
// release that Shipyard supports ships.
const execCredentialAPIVersion = "client.authentication.k8s.io/v1"

// credentialRefreshMargin is how long before a token's expiry the plugin's
// answer says it expires, so a request never goes out with a token about to
// lapse.
const credentialRefreshMargin = 2 * time.Minute

// defaultAPIURL is the API every request goes to when api_url isn't set
// (uri.CreateResourceURI).
const defaultAPIURL = "https://shipyard.build/api/v1"

// CredentialPlugin is the command a kubeconfig runs to get a fresh token for
// an environment: this CLI, with the arguments that reach `telepresence
// credential` and the settings it needs (org, config file, API URL). Env holds
// no secrets.
type CredentialPlugin struct {
	Command string
	Args    []string
	Env     map[string]string
}

// withCredentialPlugin rewrites a kubeconfig core returned so that its current
// user gets its token from plugin instead of holding one. Core's tokens
// expire after an hour on current clusters; a long-running client such as
// telepresence then asks the plugin for a new one, instead of failing.
func withCredentialPlugin(body []byte, plugin CredentialPlugin) ([]byte, error) {
	cfg, err := clientcmd.Load(body)
	if err != nil {
		return nil, fmt.Errorf("failed to parse kubeconfig: %w", err)
	}
	current, ok := cfg.Contexts[cfg.CurrentContext]
	if !ok || current == nil {
		return nil, fmt.Errorf("kubeconfig does not have a context set")
	}
	user, ok := cfg.AuthInfos[current.AuthInfo]
	if !ok || user == nil {
		return nil, fmt.Errorf("kubeconfig does not have a user for its context")
	}

	exec := &clientcmdapi.ExecConfig{
		APIVersion:      execCredentialAPIVersion,
		Command:         plugin.Command,
		Args:            plugin.Args,
		InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
	}
	for _, name := range slices.Sorted(maps.Keys(plugin.Env)) {
		exec.Env = append(exec.Env, clientcmdapi.ExecEnvVar{Name: name, Value: plugin.Env[name]})
	}

	// The plugin is the only credential: client-go refuses a user with both
	// a token and an exec plugin, and a stored token would outlive its use.
	cfg.AuthInfos[current.AuthInfo] = &clientcmdapi.AuthInfo{Exec: exec}
	return clientcmd.Write(*cfg)
}

// ExecCredential fetches the environment's kubeconfig from Shipyard and
// returns its token as a client.authentication.k8s.io/v1 ExecCredential, the
// answer a kubeconfig's exec plugin prints. When the token says when it
// expires (a JWT exp claim), the credential expires a little before that, so
// clients ask again in time; a token without one (older clusters' tokens
// never expire) is kept until the API server refuses it.
func ExecCredential(c client.Client, envID string, now time.Time) ([]byte, error) {
	body, err := fetchKubeconfig(c, envID)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve kubeconfig: %w", err)
	}
	token, err := kubeconfigToken(body)
	if err != nil {
		return nil, err
	}

	cred := clientauthv1.ExecCredential{
		TypeMeta: metav1.TypeMeta{APIVersion: execCredentialAPIVersion, Kind: "ExecCredential"},
		Status:   &clientauthv1.ExecCredentialStatus{Token: token},
	}
	if exp, ok := tokenExpiry(token); ok {
		refreshAt := exp.Add(-credentialRefreshMargin)
		if !refreshAt.After(now) {
			refreshAt = exp
		}
		t := metav1.NewTime(refreshAt)
		cred.Status.ExpirationTimestamp = &t
	}
	return json.Marshal(cred)
}

// kubeconfigToken is the bearer token of a kubeconfig's current user.
func kubeconfigToken(body []byte) (string, error) {
	cfg, err := clientcmd.Load(body)
	if err != nil {
		return "", fmt.Errorf("failed to parse kubeconfig: %w", err)
	}
	current, ok := cfg.Contexts[cfg.CurrentContext]
	if !ok || current == nil {
		return "", fmt.Errorf("kubeconfig does not have a context set")
	}
	user, ok := cfg.AuthInfos[current.AuthInfo]
	if !ok || user == nil || user.Token == "" {
		return "", errors.New("kubeconfig has no token for its user")
	}
	return user.Token, nil
}

// tokenExpiry reads a JWT's exp claim without checking its signature: it only
// decides when to ask for a new token. The API server checks the token itself.
func tokenExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp *int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp == nil || *claims.Exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(*claims.Exp, 0), true
}

// TelepresenceCredentialPlugin is the plugin a telepresence kubeconfig for
// envID runs: this executable's hidden `telepresence credential` command,
// with the org, config file and API URL this run uses. The plugin runs later,
// in telepresence's daemon, whose environment may not match this one. The API
// token isn't passed: it comes from the config file or the daemon's
// environment, as for any other command.
func TelepresenceCredentialPlugin(envID, org string) (CredentialPlugin, error) {
	exe, err := os.Executable()
	if err != nil {
		return CredentialPlugin{}, fmt.Errorf("failed to find the shipyard executable: %w", err)
	}
	args := []string{"telepresence", "credential", "--env", envID}
	if org != "" {
		args = append(args, "--org", org)
	}
	if cfg := viper.ConfigFileUsed(); cfg != "" {
		// The daemon runs the plugin from its own working directory
		if cfg, err = filepath.Abs(cfg); err != nil {
			return CredentialPlugin{}, fmt.Errorf("failed to resolve the config file path: %w", err)
		}
		args = append(args, "--config", cfg)
	}
	// Always pinned, the default included: the daemon may have started with
	// another SHIPYARD_API_URL (another mode), and must not send this
	// endpoint's API token there.
	apiURL := viper.GetString("api_url")
	if apiURL == "" {
		apiURL = defaultAPIURL
	}
	return CredentialPlugin{Command: exe, Args: args, Env: map[string]string{"SHIPYARD_API_URL": apiURL}}, nil
}
