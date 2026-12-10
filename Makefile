.DEFAULT_GOAL := build

NAME := shipyard

VERSION = $(shell git describe --always --dirty --tags)
GIT_COMMIT = $(shell git rev-parse HEAD)

LDFLAGS = -X github.com/shipyard/shipyard-cli/version.GitCommit=$(GIT_COMMIT)
LDFLAGS += -X github.com/shipyard/shipyard-cli/version.Version=$(VERSION)
LDFLAGS += -s -w

build:
	go build -o bin/$(NAME) -ldflags "$(LDFLAGS)"

build-docker:
	docker build --build-arg version=$(VERSION) --build-arg git_commit=$(GIT_COMMIT) -t shipyard .

test:
	@go test ./... -cover
	golangci-lint run

# Scans the binary as released: build first, since a stripped build is what the
# gate in CI checks.
vuln: build
	./scripts/vuln-scan.sh bin/$(NAME)

# The hosted MCP server (shipyard mcp host): image and helm release. See
# docs/mcp.md, "Deploying the hosted server". Images are built from a release
# tag on a clean tree, so the tag names exactly what runs.
MCP_HOST_IMAGE ?= us-east4-docker.pkg.dev/shipyard-infra/shipyardbuild/mcp-host
MCP_HOST_CHART := helm/charts/mcp-host

check.mcp-host-tag:
	@git describe --exact-match --tags HEAD > /dev/null 2>&1 || { echo "Build the hosted MCP image from a release tag: HEAD is $(VERSION)"; exit 1; }
	@# Untracked files too: the Dockerfile copies the whole tree, and describe --dirty ignores them.
	@test -z "$$(git status --porcelain)" || { echo "The tree has uncommitted or untracked files:"; git status --short; exit 1; }
	@# A local tag could name unmerged code: it has to be on origin, at this commit.
	@git fetch --quiet origin "refs/tags/$(VERSION)" 2> /dev/null && test "$$(git rev-parse FETCH_HEAD^{commit})" = "$$(git rev-parse HEAD)" \
	  || { echo "$(VERSION) isn't on origin at this commit: push the release tag first"; exit 1; }

mcp-host.image: check.mcp-host-tag
	docker build --platform linux/amd64 --build-arg version=$(VERSION) --build-arg git_commit=$(GIT_COMMIT) \
	  -t $(MCP_HOST_IMAGE):$(VERSION) .

mcp-host.push: mcp-host.image
	docker push $(MCP_HOST_IMAGE):$(VERSION)

chart-test:
	./scripts/chart-test.sh

# MCP_HOST_TAG: the release tag to run. SHIPYARD_MCP_CLIENT_SECRET: this
# environment's client secret, from the secret store; it goes to helm on stdin,
# never on a command line. KUBE_CONTEXT: the kube context of this environment's
# cluster, named every time so a release can't land on whichever is current.
# The fourth argument is the pull secret, for a cluster whose nodes can't read
# the registry; it has to exist in the namespace first.
# MCP_HOST_OPENAI_DOMAIN_CHALLENGE: OpenAI's domain verification token, once
# issued. Pass it on every release after that: a release without it removes the
# challenge path.
define mcp_host_install
	@test -n "$(KUBE_CONTEXT)" || { echo "KUBE_CONTEXT is required: the kube context of this environment's cluster"; exit 1; }
	@test -n "$(MCP_HOST_TAG)" || { echo "MCP_HOST_TAG is required, e.g. v1.11.0"; exit 1; }
	@test -n "$$SHIPYARD_MCP_CLIENT_SECRET" || { echo "SHIPYARD_MCP_CLIENT_SECRET is required"; exit 1; }
	@# A pattern, not grep: grep passes a value with a newline if any one line matches.
	@case "$$SHIPYARD_MCP_CLIENT_SECRET" in *[!A-Za-z0-9._~+/=-]*) echo "SHIPYARD_MCP_CLIENT_SECRET must be one token: letters, digits and ._~+/=-"; exit 1 ;; esac
	@# From the environment, never pasted into the command: a value in backticks
	@# would run before the check, and its output could pass it.
	@case "$$MCP_HOST_OPENAI_DOMAIN_CHALLENGE" in *[!A-Za-z0-9._~+/=:-]*) echo "MCP_HOST_OPENAI_DOMAIN_CHALLENGE must be one token: letters, digits and ._~+/=:-"; exit 1 ;; esac
	@# Deployed by digest, looked up now: a tag pushed again later can't change what runs.
	@digest=$$(docker buildx imagetools inspect "$(MCP_HOST_IMAGE):$(MCP_HOST_TAG)" --format '{{.Manifest.Digest}}') \
	  && case "$$digest" in sha256:*) ;; *) echo "Couldn't look up the digest of $(MCP_HOST_IMAGE):$(MCP_HOST_TAG)"; exit 1 ;; esac \
	  && printf 'mcp:\n  clientSecret: "%s"\n' "$$SHIPYARD_MCP_CLIENT_SECRET" | helm upgrade -i --atomic --timeout 5m \
	  --kube-context $(KUBE_CONTEXT) --namespace $(1) --create-namespace \
	  --set-string image.repository=$(MCP_HOST_IMAGE) \
	  --set-string image.tag=$(MCP_HOST_TAG) \
	  --set-string image.digest=$$digest \
	  --set-string mcp.resourceUrl=$(2) \
	  --set-string mcp.siteUrl=$(3) \
	  $(if $(4),--set-string 'imagePullSecrets[0].name=$(4)') \
	  $${MCP_HOST_OPENAI_DOMAIN_CHALLENGE:+--set-string mcp.openaiDomainChallenge=$$MCP_HOST_OPENAI_DOMAIN_CHALLENGE} \
	  -f - mcp-host $(MCP_HOST_CHART)
endef

mcp-host.install.production:
	$(call mcp_host_install,mcp-host,https://mcp.shipyard.build/mcp,https://shipyard.build)

mcp-host.install.qa:
	$(call mcp_host_install,qa-mcp-host,https://mcp.qa.shipyard.build/mcp,https://qa.shipyard.build,private-registry-auth)

.PHONY: check.mcp-host-tag mcp-host.image mcp-host.push chart-test mcp-host.install.production mcp-host.install.qa
