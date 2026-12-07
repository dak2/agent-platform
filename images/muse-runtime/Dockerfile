# Not documented by kagent: extending its runtime image. Harness workload.image only needs a digest-pinned
#   image, so we keep the base's user, HOME and ENTRYPOINT and only add tools.
#   https://github.com/kagent-dev/kagent/blob/v1.0.1/go/Dockerfile
# Build context is the repo root.

# Not kagent's controller image: golang-adk is the runtime of kagent Harnesses (index digest of tag 1.0.1).
ARG BASE_IMAGE=ghcr.io/kagent-dev/kagent/golang-adk:1.0.1@sha256:d3b1151d39c529a6f921a58a995ff699963012001d2e5075f69bf613abebc24d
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
# Not GOPROXY to the internet: no egress, so missing modules fail fast; repos with vendor/ use it.
# Not cgo: the base has no C compiler (no `go test -race`).
ENV PATH=/usr/local/go/bin:/home/kagent/go/bin:$PATH \
    GOTOOLCHAIN=local \
    GOMODCACHE=/opt/go/pkg/mod \
    GOPROXY=off \
    CGO_ENABLED=0
