# Not a base image: kagent mounts the whole image read-only as the skill source, so it holds package files only.
#   https://github.com/kagent-dev/kagent/blob/v1.0.1/docs/architecture/configuration-and-compilation.md#oci-skill-delivery
# Build context is the tree from scripts/build-skills.sh, not the repo root.
FROM scratch
COPY . /
