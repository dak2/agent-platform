# claude on kagent's Claude Code Harness, plus Go (claude runs the repo's tests in its sandbox).
# Not documented by kagent: extending its runtime image. Harness workload.image only needs a digest-pinned
#   image, so we keep the base's user and HOME and only add tools and an entrypoint.
#   https://github.com/kagent-dev/kagent/blob/v1.0.1/go/harness/claude/Dockerfile
# Build context is the repo root.

# Not golang-adk: this base runs the unmodified Claude Code binary (2.1.285), which can sign in with a Claude plan.
ARG BASE_IMAGE=ghcr.io/kagent-dev/kagent/claude-harness:1.0.1@sha256:111d28bc8552469b028d91ecd2352c9d44811aba07be12b1e6868db7948f904e
# Not a newer minor: stay in step with go.mod's `go` line, which CI uses too.
ARG GO_IMAGE=golang:1.25-alpine3.24@sha256:1ae0735f00daffa3aaf1363a5184c0d2dc55c78e3db4ec70241cdac97bf84b59

FROM ${GO_IMAGE} AS go

# Not downloads at test time: agents have no internet.
FROM ${GO_IMAGE} AS mods
ENV GOMODCACHE=/opt/go/pkg/mod GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download all && go mod verify

FROM ${BASE_IMAGE}
COPY --from=go /usr/local/go /usr/local/go
COPY --from=mods /opt/go/pkg/mod /opt/go/pkg/mod
COPY --chmod=0755 images/claude-runtime/entrypoint.sh /usr/local/bin/claude-plan-entrypoint
# Not left to the prompt: on a plan login Claude Code adds server-side WebSearch, which egress cannot block,
#   and can pull the account's claude.ai connectors and plugins. Managed settings apply despite kagent's
#   `--setting-sources ""` and `--dangerously-skip-permissions`.
#   https://code.claude.com/docs/en/settings#settings-precedence
# Not a bare COPY: --chmod also applies to the parent it creates, and a 0644 dir hides the file from user 65532.
USER root
RUN install -d -m 0755 /etc/claude-code
COPY --chmod=0644 images/claude-runtime/managed-settings.json /etc/claude-code/managed-settings.json
USER 65532:65532
# Not GOPROXY to the internet: no egress, so missing modules fail fast; repos with vendor/ use it.
# Not cgo: the base has no C compiler (no `go test -race`).
ENV PATH=/usr/local/go/bin:/data/go/bin:$PATH \
    GOTOOLCHAIN=local \
    GOMODCACHE=/opt/go/pkg/mod \
    GOPROXY=off \
    CGO_ENABLED=0
ENTRYPOINT ["/usr/local/bin/claude-plan-entrypoint"]
