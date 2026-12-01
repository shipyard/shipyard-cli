package k8s

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	clientauthv1 "k8s.io/client-go/pkg/apis/clientauthentication/v1"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

// jwt is an unsigned token with the given claims: the plugin reads exp only.
func jwt(t *testing.T, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"RS256"}`)) + "." + enc(payload) + ".c2ln"
}

// tokenKubeconfig is a kubeconfig as core returns it, with token for its user.
func tokenKubeconfig(server, token string) []byte {
	return []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: env
  cluster:
    server: %s
contexts:
- name: env
  context:
    cluster: env
    namespace: app-ns
    user: environment-user
current-context: env
users:
- name: environment-user
  user:
    token: %s
`, server, token))
}

type staticRequester struct {
	body  []byte
	err   error
	calls int
}

func (r *staticRequester) Do(_, _, _ string, _ any) ([]byte, error) {
	r.calls++
	return r.body, r.err
}

func decodeCredential(t *testing.T, out []byte) clientauthv1.ExecCredential {
	t.Helper()
	var cred clientauthv1.ExecCredential
	if err := json.Unmarshal(out, &cred); err != nil {
		t.Fatalf("not an ExecCredential: %v\n%s", err, out)
	}
	if cred.APIVersion != "client.authentication.k8s.io/v1" || cred.Kind != "ExecCredential" {
		t.Errorf("got %s %s, want client.authentication.k8s.io/v1 ExecCredential", cred.APIVersion, cred.Kind)
	}
	if cred.Status == nil {
		t.Fatal("no status")
	}
	return cred
}

// A minted token says when it expires: the credential expires a little
// before, so the client asks for a new one in time.
func TestExecCredentialExpiresBeforeTheToken(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	exp := now.Add(time.Hour)
	token := jwt(t, map[string]any{"exp": exp.Unix(), "sub": "system:serviceaccount:app-ns:shipyard-user"})
	c := client.New(&staticRequester{body: tokenKubeconfig("https://10.0.16.200:6443", token)}, func() string { return "" })

	out, err := ExecCredential(c, "env-id", now)
	if err != nil {
		t.Fatal(err)
	}
	cred := decodeCredential(t, out)
	if cred.Status.Token != token {
		t.Errorf("token %q, want the kubeconfig's", cred.Status.Token)
	}
	if cred.Status.ExpirationTimestamp == nil {
		t.Fatal("no expirationTimestamp for a token that expires")
	}
	if got, want := cred.Status.ExpirationTimestamp.Time, exp.Add(-credentialRefreshMargin); !got.Equal(want) {
		t.Errorf("expires %v, want %v", got, want)
	}
}

// A token already inside the margin still gets its own expiry, never one in
// the past, which would make the client loop on the plugin.
func TestExecCredentialNearExpiryUsesTheTokensExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	exp := now.Add(time.Minute)
	token := jwt(t, map[string]any{"exp": exp.Unix()})
	c := client.New(&staticRequester{body: tokenKubeconfig("https://10.0.16.200:6443", token)}, func() string { return "" })

	out, err := ExecCredential(c, "env-id", now)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeCredential(t, out).Status.ExpirationTimestamp; got == nil || !got.Time.Equal(exp) {
		t.Errorf("expires %v, want %v", got, exp)
	}
}

// Older clusters still hand out never-expiring tokens (legacy Secrets have
// no exp claim): no expiry, so the client keeps the token until it is refused.
func TestExecCredentialWithoutExpiry(t *testing.T) {
	for name, token := range map[string]string{
		"legacy JWT without exp": jwt(t, map[string]any{"sub": "system:serviceaccount:app-ns:shipyard-user"}),
		"opaque token":           "abcdef.0123456789abcdef",
	} {
		t.Run(name, func(t *testing.T) {
			c := client.New(&staticRequester{body: tokenKubeconfig("https://10.0.16.200:6443", token)}, func() string { return "" })
			out, err := ExecCredential(c, "env-id", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			cred := decodeCredential(t, out)
			if cred.Status.Token != token {
				t.Errorf("token %q, want %q", cred.Status.Token, token)
			}
			if cred.Status.ExpirationTimestamp != nil {
				t.Errorf("expires %v, want no expiry", cred.Status.ExpirationTimestamp)
			}
		})
	}
}

func TestExecCredentialFailsWithoutAToken(t *testing.T) {
	noToken := strings.Replace(string(tokenKubeconfig("https://10.0.16.200:6443", "x")), "    token: x\n", "", 1)
	for name, r := range map[string]*staticRequester{
		"no token in the kubeconfig": {body: []byte(noToken)},
		"request refused":            {err: fmt.Errorf("404 Application kubeconfig not found")},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := ExecCredential(client.New(r, func() string { return "" }), "env-id", time.Now())
			if err == nil {
				t.Fatalf("no error, printed %s", out)
			}
		})
	}
}

// The kubeconfig telepresence gets holds no token, only the plugin, and
// client-go accepts it: it runs the plugin for each request's credential.
func TestWithCredentialPluginReplacesTheToken(t *testing.T) {
	token := jwt(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix()})
	plugin := CredentialPlugin{
		Command: "/usr/local/bin/shipyard",
		Args:    []string{"telepresence", "credential", "--env", "env-id", "--org", "my-org"},
		Env:     map[string]string{"SHIPYARD_API_URL": "https://shipyard.example.com/api/v1"},
	}

	out, err := withCredentialPlugin(tokenKubeconfig("https://10.0.16.200:6443", token), plugin)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), token) {
		t.Errorf("the saved kubeconfig still holds the token:\n%s", out)
	}

	cfg, err := clientcmd.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	user := cfg.AuthInfos["environment-user"]
	if user == nil || user.Exec == nil {
		t.Fatalf("no exec plugin for the context's user: %+v", cfg.AuthInfos)
	}
	if user.Token != "" || user.TokenFile != "" {
		t.Errorf("user keeps a token: %+v", user)
	}
	exec := user.Exec
	if exec.APIVersion != "client.authentication.k8s.io/v1" || exec.Command != plugin.Command ||
		strings.Join(exec.Args, " ") != strings.Join(plugin.Args, " ") ||
		exec.InteractiveMode != clientcmdapi.NeverExecInteractiveMode {
		t.Errorf("exec %+v, want plugin %+v", exec, plugin)
	}
	if len(exec.Env) != 1 || exec.Env[0].Name != "SHIPYARD_API_URL" || exec.Env[0].Value != plugin.Env["SHIPYARD_API_URL"] {
		t.Errorf("env %+v", exec.Env)
	}
	if ctx := cfg.Contexts[cfg.CurrentContext]; ctx == nil || ctx.Namespace != "app-ns" {
		t.Errorf("context lost its namespace: %+v", ctx)
	}

	restCfg, err := clientcmd.NewDefaultClientConfig(*cfg, nil).ClientConfig()
	if err != nil {
		t.Fatalf("client-go refuses the kubeconfig: %v", err)
	}
	if restCfg.ExecProvider == nil || restCfg.BearerToken != "" {
		t.Errorf("rest config: exec %v, bearer token set %v", restCfg.ExecProvider, restCfg.BearerToken != "")
	}
}

// End to end through client-go: a request with the telepresence kubeconfig
// runs the plugin and sends the token it prints (client-go sends an exec
// plugin's token only over TLS). The plugin here is a script
// standing in for `shipyard telepresence credential`.
func TestTelepresenceKubeconfigRunsThePlugin(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("needs /bin/sh")
	}
	token := jwt(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix()})
	var gotAuth string
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"PodList","apiVersion":"v1","items":[]}`))
	}))
	t.Cleanup(api.Close)

	cred, err := ExecCredential(client.New(&staticRequester{body: tokenKubeconfig(api.URL, token)}, func() string { return "" }), "env-id", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	credFile := filepath.Join(dir, "cred.json")
	if err := os.WriteFile(credFile, cred, 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "plugin.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat \"$CRED_FILE\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	out, err := withCredentialPlugin(tokenKubeconfig(api.URL, token), CredentialPlugin{
		Command: script,
		Env:     map[string]string{"CRED_FILE": credFile},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The test server's certificate isn't in the kubeconfig
	out = []byte(strings.Replace(string(out), "    server: ", "    insecure-skip-tls-verify: true\n    server: ", 1))
	clientCfg, err := clientcmd.NewClientConfigFromBytes(out)
	if err != nil {
		t.Fatal(err)
	}
	restCfg, err := clientCfg.ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	cs, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cs.CoreV1().Pods("app-ns").List(t.Context(), metav1.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer "+token {
		t.Errorf("Authorization %q, want the plugin's token", gotAuth)
	}
}

func TestTelepresenceCredentialPluginArgs(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Reset()
	viper.Set("api_url", "https://shipyard.example.com/api/v1")
	viper.Set("api_token", "config-token")
	t.Setenv("SHIPYARD_API_TOKEN", "")

	plugin, err := TelepresenceCredentialPlugin("env-id", "my-org")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(plugin.Command) {
		t.Errorf("command %q is not absolute: telepresence's daemon runs it from elsewhere", plugin.Command)
	}
	if got, want := strings.Join(plugin.Args, " "), "telepresence credential --env env-id --org=my-org"; got != want {
		t.Errorf("args %q, want %q", got, want)
	}
	want := map[string]string{
		"SHIPYARD_API_URL": "https://shipyard.example.com/api/v1",
		// From the config file: the daemon's own SHIPYARD_API_TOKEN is masked
		"SHIPYARD_API_TOKEN": "",
		tokenHashEnv:         tokenHash("config-token"),
	}
	if !maps.Equal(plugin.Env, want) {
		t.Errorf("env %v, want %v", plugin.Env, want)
	}
	for _, v := range plugin.Env {
		if strings.Contains(v, "config-token") {
			t.Errorf("plugin env carries the API token: %v", plugin.Env)
		}
	}

	// A token from the environment isn't masked or written down: the plugin
	// checks the daemon's against its hash. The default API URL is pinned.
	viper.Reset()
	t.Setenv("SHIPYARD_API_TOKEN", "env-token")
	plugin, err = TelepresenceCredentialPlugin("env-id", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(plugin.Args, " "), "telepresence credential --env env-id --org="; got != want {
		t.Errorf("args %q, want %q", got, want)
	}
	want = map[string]string{"SHIPYARD_API_URL": "https://shipyard.build/api/v1", tokenHashEnv: tokenHash("env-token")}
	if !maps.Equal(plugin.Env, want) {
		t.Errorf("env %v, want %v", plugin.Env, want)
	}

	// A relative --config is made absolute: telepresence's daemon runs the
	// plugin from another directory.
	viper.Reset()
	viper.SetConfigFile("config.yaml")
	plugin, err = TelepresenceCredentialPlugin("env-id", "")
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if got, want := strings.Join(plugin.Args, " "), "telepresence credential --env env-id --org= --config "+filepath.Join(wd, "config.yaml"); got != want {
		t.Errorf("args %q, want %q", got, want)
	}
}

// Without an API token there is nothing to refresh with: connect fails early.
func TestTelepresenceCredentialPluginNeedsAToken(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Reset()
	t.Setenv("SHIPYARD_API_TOKEN", "")
	if _, err := TelepresenceCredentialPlugin("env-id", ""); err == nil {
		t.Fatal("no error without an API token")
	}
}

// The plugin sends only the token connect used, never one the daemon picked
// up elsewhere (another mode's endpoint).
func TestCheckPluginToken(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Reset()

	t.Setenv("SHIPYARD_API_TOKEN", "prod-token")
	os.Unsetenv(tokenHashEnv)
	if err := CheckPluginToken(); err != nil {
		t.Errorf("not run as a plugin: %v", err)
	}

	t.Setenv(tokenHashEnv, tokenHash("prod-token"))
	if err := CheckPluginToken(); err != nil {
		t.Errorf("same token refused: %v", err)
	}

	t.Setenv(tokenHashEnv, tokenHash("qa-token"))
	if err := CheckPluginToken(); err == nil {
		t.Error("another token accepted")
	}

	// From the config file, with the daemon's variable masked
	t.Setenv("SHIPYARD_API_TOKEN", "")
	viper.Set("api_token", "qa-token")
	if err := CheckPluginToken(); err != nil {
		t.Errorf("config token refused: %v", err)
	}
}
