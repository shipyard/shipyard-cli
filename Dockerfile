# The image sets GOTOOLCHAIN=local, so it must be at least go.mod's go directive. Same Go as
# GO_VERSION in .github/workflows/release.yaml, pinned by digest (the multi-arch index).
FROM golang:1.27.5@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build

WORKDIR /app

COPY go.mod .
COPY go.sum .
RUN go mod download
COPY . .

ARG version
ARG git_commit
ENV VERSION=$version
ENV GIT_COMMIT=$git_commit

# SY errors out obtaining VCS status: exit status 128
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -o /shipyard \
    -ldflags "-s -w -X github.com/shipyard/shipyard-cli/version.Version=${VERSION} -X github.com/shipyard/shipyard-cli/version.GitCommit=${GIT_COMMIT}"

# Alpine pinned by digest (alpine:3.25.0, the multi-arch index); apk upgrade takes the security
# fixes (openssl) released since. To update: docker buildx imagetools inspect alpine:<tag>.
FROM alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
RUN apk --no-cache upgrade
COPY --from=build /shipyard /usr/local/bin

# The hosted MCP server holds its client secret and users' exchanged tokens;
# nothing in it needs root, and :8080 isn't a privileged port.
RUN adduser -D -u 10001 shipyard
USER 10001

# The hosted MCP server runs this image with: shipyard mcp host --listen :8080
EXPOSE 8080
