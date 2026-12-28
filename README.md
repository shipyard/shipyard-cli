# The Shipyard CLI

A tool to manage Ephemeral Environments on the Shipyard platform.

Using an AI assistant? The CLI includes an MCP server: see [Use Shipyard from an AI assistant](#use-shipyard-from-an-ai-assistant-mcp).

## Installation

Releases are built for Linux, macOS and Windows on amd64 and arm64. macOS needs 13 Ventura or later; 1.13.1 is the last
release that runs on macOS 12 (`curl https://www.shipyard.sh/install.sh | SHIPYARD_VERSION=1.13.1 bash`).

- **Linux and macOS**
    ```
    curl https://www.shipyard.sh/install.sh | bash
    ```
  It installs to `/usr/local/bin`, using `sudo` only if it can't write there. To install somewhere else, such as a
  directory you own, set `SHIPYARD_INSTALL_DIR`:
    ```
    curl https://www.shipyard.sh/install.sh | SHIPYARD_INSTALL_DIR="$HOME/.local/bin" bash
    ```
- **Windows**
  Navigate to the [releases page](https://github.com/shipyard/shipyard-cli/releases) and download the executable for
  Windows.

- **Homebrew**
    ```
    brew tap shipyard/tap
    brew install shipyard
    ```

### Verifying a download

Every release publishes a `checksums.txt` with the SHA-256 of each binary. The install script checks the binary
against it and refuses to install on a mismatch. To check a binary you downloaded yourself:

```bash
grep " shipyard-darwin-arm64$" checksums.txt | shasum -a 256 -c -
```

`checksums.txt` comes from the same release as the binary, so it catches a corrupted or truncated download, not a
release whose files were replaced. The attestation below is the check that the binary was built by this repo's release
workflow.

In releases after 1.9.0, each binary also has a signed build provenance attestation, showing which workflow run,
commit and tag built it, and an SPDX SBOM (`shipyard-<os>-<arch>.sbom.json`; `.exe.sbom.json` on Windows) listing
what it was built from. Verify the attestation with the [GitHub CLI](https://cli.github.com), naming the release you
downloaded (here v1.10.0):

```bash
gh attestation verify shipyard-darwin-arm64 -R shipyard/shipyard-cli \
  --signer-workflow shipyard/shipyard-cli/.github/workflows/release.yaml \
  --source-ref refs/tags/v1.10.0
```

Keep `--source-ref`: without it, the check passes for anything a copy of the workflow signed on any branch, not just
that release's tag build.

The check names the tag, not its commit. A withdrawn release's attestations aren't deleted, so if a version is ever
released again under the same tag, its withdrawn binaries still pass. To pin the commit as well, add
`--source-digest <commit SHA>` with the commit the tag points to.

### Rebuilding a release

Releases after 1.10.0 are reproducible: building the release tag again, with the same Go and GoReleaser versions,
gives byte-identical binaries in any directory. The versions are `GO_VERSION` and `GORELEASER_VERSION` in that tag's
`.github/workflows/release.yaml`. With that GoReleaser installed, and `GO_VERSION` in place of `1.27.5` below
(`GOTOOLCHAIN` makes Go use exactly that version, downloading it if needed, and `GOFLAGS=` drops any of your own
build flags):

```bash
git clone https://github.com/shipyard/shipyard-cli && cd shipyard-cli
git checkout vX.Y.Z
GOTOOLCHAIN=go1.27.5 GOFLAGS= goreleaser release --clean --skip=publish,sbom
grep " shipyard-linux-amd64$" dist/checksums.txt
```

The digest should match the same line in the release's `checksums.txt`. If it doesn't, check your Go and GoReleaser
versions (`GOTOOLCHAIN=go1.27.5 go version`, `goreleaser --version`) before suspecting the release. The release
workflow checks this on every release commit before it builds the release (`scripts/check-reproducible.sh`). SBOMs
aren't reproducible: they record when they were generated. Their entry for the CLI's own module shows the version
`(devel)`, because the build leaves out Go's VCS stamp; `shipyard --version` prints the release version.

## Upgrading

```bash
shipyard upgrade
```

`shipyard update` does the same thing. It installs the latest release and shows its release notes. A Homebrew install
is upgraded with `brew upgrade shipyard`; any other install downloads the release binary, verifies it against the
release's `checksums.txt`, checks that it runs on this system (`--version`), and replaces the running binary. A
release that can't run here, such as one that needs a newer macOS, is refused and the current binary is left in place.
If the binary is in a directory you can't write to, such as `/usr/local/bin`, run `sudo shipyard upgrade`.

Add `--prerelease` to include pre-releases, or `--force` to reinstall the current release (for a Homebrew install, use
`brew reinstall shipyard` instead).

### Upgrading from 1.9.0 or earlier

The `shipyard update` in 1.9.0 and earlier compares versions as text, so it reports 1.10.0 and later as older than
what you have. Upgrade once the way you installed, and `shipyard upgrade` works from then on:

- **Linux and macOS:** `curl https://www.shipyard.sh/install.sh | bash`
- **Windows:** download the executable from the [releases page](https://github.com/shipyard/shipyard-cli/releases)
- **Homebrew:** `brew upgrade shipyard`

### Update notices

When a new release is out, the CLI tells you after a command finishes, at most once a day:

```
A new version of shipyard is available: 1.9.0 → 1.10.0
Run `shipyard upgrade` to install it. Release notes: https://github.com/shipyard/shipyard-cli/releases/tag/v1.10.0
```

It never asks anything or waits for input. The check runs in the background while your command runs; if it hasn't
finished when the command does, the CLI waits at most a second for it. That only happens when it's asking GitHub, about
once a day or to fetch release notes you missed. The first run after an upgrade made any other way, such as
`brew upgrade`, shows those notes.

The message goes to stderr, and only when stderr is a terminal. It's never shown in CI, inside AI coding agents that
identify themselves (Claude Code, Codex, Cursor's agent, Gemini CLI), or for `shipyard mcp serve`. To turn it off, set
`SHIPYARD_NO_UPDATE_CHECK=1` or add `update_check: false` to `~/.shipyard/config.yaml`.

### Turning off self-update

On a self-hosted Shipyard that can't reach GitHub, the CLI comes with your Shipyard release instead. Turn off
self-update there with `self_update: false` in `~/.shipyard/config.yaml`, or `SHIPYARD_SELF_UPDATE=false`. The CLI then
never contacts GitHub: no update notice, no background check from `shipyard mcp serve`, and `shipyard upgrade` refuses
with a message saying self-update is off. `update_check: false` only turns off the notice and background check.

## Login

Run `shipyard login` to initialize the CLI. This will prompt you to log in to Shipyard in the browser. The CLI will then
save your API token in a local config. You're ready to start running commands.

### Self-hosted Shipyard

To use a self-hosted Shipyard, point the CLI at its API in `~/.shipyard/config.yaml` (or with `SHIPYARD_API_URL`)
before logging in:

```yaml
api_url: https://shipyard.example.internal/api/v1
self_update: false
```

`shipyard login` then opens that host's login page, and every command calls that API. Set `self_update: false` if the
install can't reach GitHub (see [Turning off self-update](#turning-off-self-update)).

If you've already logged in to another Shipyard (such as shipyard.build), `shipyard login` keeps that token and says
you're logged in. Remove `api_token` from the config file (and unset `SHIPYARD_API_TOKEN`) before logging in to the
self-hosted install.

### Or Set Your Token Manually

Set your Shipyard API token as the value of the `SHIPYARD_API_TOKEN` environment variable.

You can get it by going to [your profile page](https://shipyard.build/profile).

You can get in touch with us at [support@shipyard.build](mailto:support@shipyard.build) if you would like to enable API
access for your org. If you have any other questions, feel free to join
our community [Slack](https://join.slack.com/t/shipyardcommunity/shared_invite/zt-x830cx39-BuiQKZwvhG7zGRTXAvojVQ).

```bash
shipyard set token
```

Alternatively, you can use a configuration file stored in `$HOME/.shipyard/config.yaml` by default.
When you run the CLI for the first time, it will create a default empty config that you can then edit.

You can also specify a non-default config path with the `--config {path}` flag added to any command.

Add any configuration values in your config and ensure the file follows YAML syntax.
For example:

```yaml
api_token: <your-token>
org: <your-non-default-org>
```

The values of your environment variables override their corresponding values in the config.

## Basic usage

### Get all orgs you are a member of

```bash
shipyard get orgs
```

### Set the global default org

```bash
shipyard set org {org-name}
```

### Get the currently configured org

```bash
shipyard get org
```

### List all environments

```bash
shipyard get environments
```

Available flags:

| Name                | Description                                          | Type    | Default Value    |
|---------------------|------------------------------------------------------|---------|------------------|
| branch              | Filter by branch name                                | string  |                  |
| deleted             | Return deleted environments                          | boolean | false            |
| json                | Print the complete JSON output                       | boolean | false            |
| name                | Filter by name of the application                    | string  |                  |
| org-name            | Filter by org name, if you are part of multiple orgs | string  | your default org |
| page                | Page number requested                                | int     | 1                |
| page-size           | Page size requested                                  | int     | 20               |
| pull-request-number | Filter by pull request number                        | string  |                  |
| repo-name           | Filter by repo name                                  | string  |                  |

**Examples:**

- List all environments running the repo `flask-backend` on branch `main`:

```bash
shipyard get environments --repo-name flask-backend --branch main
```

- List all deleted environments:

```bash
shipyard get environments --deleted
```

### Get details for a specifc environment by its UUID

```bash
shipyard get environment {environment_uuid}
```

Available flags:

| Name     | Description                                          | Type    | Default Value    |
|----------|------------------------------------------------------|---------|------------------|
| json     | Print the complete JSON output                       | boolean | false            |
| org      | Org of the environment, if you are part of multiple orgs | string  | your default org |
| bypass-token | Print only the environment's bypass token, for scripts | boolean | false |

`--bypass-token` lets a script use the token without anyone typing or printing it:

```bash
SHIPYARD_TOKEN=$(shipyard get environment {environment_uuid} --bypass-token) && \
  export SHIPYARD_TOKEN && curl -b "shipyard_token=$SHIPYARD_TOKEN" https://your-environment-url/
```

### Stop a running environment

```bash
shipyard stop environment {environment_uuid}
```

### Restart a stopped environment

```bash
shipyard restart environment {environment_uuid}
```

### Cancel ongoing build for an environment

```bash
shipyard cancel environment {environment_uuid}
```

### Rebuild an environment

```bash
shipyard rebuild environment {environment_uuid}
```

### Choose what a pull request shares

For applications with overlay environments, where a pull request runs only the services it needs:

```bash
# What each service does, and why
shipyard get overlay {environment_uuid}

# See what the next build would run with its own redis, then save it and rebuild
shipyard set overlay {environment_uuid} --service redis=copy --preview
shipyard set overlay {environment_uuid} --service redis=copy --rebuild
```

`shipyard set overlay --help` lists the other settings.

The services that a pull request doesn't run are answered by a shared baseline:

```bash
# Which commits it runs, how far behind they are, and which pull requests use it
shipyard get overlay-baseline {environment_uuid}

# Make one of the newest commits, or have a pull request use the newest one
shipyard rebuild overlay-baseline {environment_uuid}
```

With the base environment's ID, see what would make every pull request smaller, and check which services keep requests in
the pull request:

```bash
# How many services pull requests run, and what Shipyard suggests
shipyard get overlay-suggestions {environment_uuid}

# Say that the service api doesn't need the folder docs
shipyard set overlay-suggestion {environment_uuid} --folder owner/repo:docs --service api

# Send test requests. `shipyard get overlay` shows the results
shipyard test overlay-headers {environment_uuid} --path /products
```

### Revive a deleted environment

```bash
shipyard revive environment {environment_uuid}
```

### Deploy a detached environment

Create a new, independent ("detached") environment by cloning an existing application build.
Requires detached environments to be enabled for your org.

```bash
shipyard detached deploy {application_build_uuid} --name my-detached-env
```

Override branches per-repo and control whether the detached environment rebuilds on new commits:

```bash
# Override the branch for a repo, and never rebuild on new commits
shipyard detached deploy {application_build_uuid} --name my-detached-env --branch web=feature-x --build-on-commit never

# Per-repo build-on-commit settings (always | inherit | never)
shipyard detached deploy {application_build_uuid} --build-on-commit-for web=always --build-on-commit-for api=never
```

### Delete a detached environment

Pass the environment UUID, or the UUID of any of its application builds (the one in the build
detail page's URL). Only detached environments can be deleted this way; a base, pull request or
remote environment is refused. Deleting one that is already deleted succeeds again.

```bash
shipyard detached delete {environment_uuid}
shipyard detached delete {application_build_uuid}
```

### Get all services and exposed ports for an environment

```bash
shipyard get services --env {environment_uuid}
```

A Compose app lists its services. A Helm chart app lists the workloads its chart runs (Deployments,
StatefulSets, Jobs and so on, with the container ports their pods declare). Both also list the
backing services Shipyard runs for the app, marked `backing`: `aws-emulator`, `preview-postgres`
and `preview-mysql`. `exec`, `logs` and `port-forward` take any of these names. For a Helm workload
you can also drop the release prefix (`--service web` for `myrelease-web`) when only one workload
ends that way. When two services share a name (a Deployment and a StatefulSet both called `cache`,
or a workload named like a backing service), `get services` lists them by kind-qualified names such
as `deployment/cache`, `statefulset/cache` or `backing/preview-postgres`; pass one of those.

All of this needs port forwarding enabled for the environment. Without it, a Compose app lists
its services alone and `exec`, `logs` and `port-forward` say port forwarding is off.

### Exec into a running environment's service

Execute any command with any arguments and flags in a given service for a **running** environment. Pass any command
arguments after a double slash. The session keeps the environment from being stopped as idle only while you type in it, for up to 12 hours.

```bash
shipyard exec --env {environment_uuid} --service {service_name} -- bash
```

### Port forward a running environment's service's port

```bash
shipyard port-forward --env {environment_uuid} --service {service_name} --ports {local_port}:{service_container_port}
```

Port-forwarding a backing service prints how to connect to it: for `aws-emulator`, the
`--endpoint-url` and the emulator's dummy `test` credentials; for a preview database, the client
command and how to read its admin password from its pod.

```bash
shipyard port-forward --env {environment_uuid} --service aws-emulator --ports 4566:4566
shipyard port-forward --env {environment_uuid} --service preview-postgres --ports 5433:5432
```

An open `port-forward` or `logs --follow` keeps the environment from being stopped as idle for up to 12 hours.

### Get logs for a running environment's service

```bash
shipyard logs --env {environment_uuid} --service {service_name}
```

### Visit an environment

```bash
shipyard visit {environment_uuid}
```

Available flags:

| Name   | Description                   | Type    | Default Value |
|--------|-------------------------------|---------|---------------|
| follow | Follow the logs output        | boolean | false         |
| tail   | # of recent log lines to show | int     | 3000          |

### Cluster access for exec, logs, port-forward and Telepresence

These commands need CLI v1.4.0 or later: each run fetches fresh, short-lived credentials for the environment's
cluster from Shipyard. Check your version with `shipyard --version` and update with `shipyard upgrade` (see
[Upgrading](#upgrading)).

`exec` and `port-forward` connect over WebSockets and fall back to SPDY when the cluster or a proxy in between
can't use them. If a network in between breaks WebSocket connections, set `SHIPYARD_KUBE_WEBSOCKETS=false` to use
SPDY only.

When Shipyard refuses a request, the error says why and what to do next:

| Error | What to do |
|-------|------------|
| Shipyard denied this request | Check you can still open the environment. Port forwarding may be off for your org: ask an org admin. |
| Shipyard kube token refused | Run the command again. If it keeps failing, run `shipyard login`. |
| The environment moved | Run the command again. |
| Too many open sessions | Close other `exec`, `logs` or `port-forward` sessions to the environment. |
| Shipyard can't check access / the cluster can't be reached | Try again in a minute. |

## Work with volumes

### List all volumes in an environment

```bash
shipyard get volumes --env {environment_uuid}
```

### List all volume snapshots in an environment

```bash
shipyard get snapshots --env {environment_uuid}
```

### Reset a volume in an environment

```bash
shipyard reset volume --env {environment_uuid}
```

### Create a snapshot in an environment

```bash
shipyard create snapshot --env {environment_uuid}
```

### Load a volume snapshot in an environment

```bash
shipyard load snapshot --env {environment_uuid} --sequence-number {n}
```

### Upload a file to a volume in an environment

```bash
shipyard upload volume --env {environment_uuid} --volume {volume} --file {filepath.bz2}
```

### Call the REST API directly

```bash
shipyard api /api/v1/environment
shipyard api -X PUT /api/v1/environment/{environment_uuid}/env-vars --input body.json
```

Paths must start with `/api/v1` or `/api/v2`; your token and org are added for you.
`bypass_token` and kubeconfig credentials are redacted unless you pass `--include-secrets`.

### Connect to telepresence
```bash
shipyard telepresence connect --env {environment_uuid}
```

From there, you'll be able to communicate directly with all pods in the namespace.  You _may_ have to use the
namespace hostname to communicate with services, which you can get via `telepresence status` under the Namespace field.  For example, to communicate with redis, you'd use redis.shipyard-app-build-{uuid}

Environment tokens expire after an hour. The kubeconfig this writes (`~/.shipyard/kubeconfig`) holds no token: telepresence runs
`shipyard telepresence credential` for a new one whenever the last expires, so a session can run all day. That command uses the
same API URL and API token as the connect did: a token from your config file is read from there again, and one from
`SHIPYARD_API_TOKEN` must still be in the environment telepresence's daemon started with. If it isn't (the daemon started
under another mode or token), run `telepresence quit -s` and connect again.

`exec`, `logs` and `port-forward` fetch a new token each time they start, and a session that started keeps running after its token expires.


## Build executable from code:

You can make an executable by running the following command:

```bash
make
```

To run this new executable:

```bash
./shipyard
```

## Enable Autocompletion

### Bash

This script depends on the `bash-completion` package. If it is not installed already, you can install it via your OS's
package manager.
To load completions in your current shell session:

```
source <(shipyard completion bash)
```

To load completions for every new session, execute the following once.

On Linux:

```
shipyard completion bash > /etc/bash_completion.d/shipyard
```

On macOS:

```
shipyard completion bash > $(brew --prefix)/etc/bash_completion.d/shipyard
```

### Zsh

If shell completion is not already enabled in your environment, you will need to enable it. You can execute the
following once:

```
echo "autoload -U compinit; compinit" >> ~/.zshrc
```

To load completions in your current shell session:

```
source <(shipyard completion zsh); compdef _shipyard shipyard
```

To load completions for every new session, execute the following once.

On Linux:

```
shipyard completion zsh > "${fpath[1]}/_shipyard"
```

On macOS:

```
shipyard completion zsh > $(brew --prefix)/share/zsh/site-functions/_shipyard
```

You will need to start a new shell for this setup to take effect.

### Fish

To load completions in your current shell session:

```
$ shipyard completion fish | source
```

To load completions for each session, execute once:

```
shipyard completion fish > ~/.config/fish/completions/shipyard.fish
```

### PowerShell

To load completions in your current shell session:

```
shipyard completion powershell | Out-String | Invoke-Expression
```

To load completions for every new session, run:

```
shipyard completion powershell > shipyard.ps1
```

and source this file from your PowerShell profile.

## Use Shipyard from an AI assistant (MCP)

`shipyard mcp serve` runs a [Model Context Protocol](https://modelcontextprotocol.io) server, so an
assistant such as Claude Code, Claude Desktop, Cursor or Codex can list, inspect, rebuild and configure your
environments, read service logs, manage volumes, and verify a pushed change against its environment.

With the CLI logged in, add it to Claude Code:

```bash
claude mcp add shipyard -- shipyard mcp serve
```

Then ask things like:

- "Which environments are running for the `web` repo?"
- "Show me the `api` service's logs on my branch's environment."
- "Why did the latest build of this environment fail?"
- "Set `FEATURE_FLAGS=beta` on this environment and restart the `worker` service."
- "I just pushed. Verify the change against its environment." (or `/mcp__shipyard__verify`)

See the **[MCP guide](docs/mcp.md)** for setting it up in other clients, configuration, the full tool list,
the `verify` prompt, and troubleshooting.
