#!/usr/bin/env bash
# Assembles the skills image tree: pstack at PSTACK_COMMIT as two Agent Plugins packages, plus licenses,
# plus each of our own packages skills/<package>/skills/<skill>/SKILL.md as package <package>.
# Not one package: kagent selects at most 50 skills per plugin and pstack has more.
# Not the upstream .claude-plugin: the Go ADK rejects Claude-format plugins.
#   https://github.com/kagent-dev/kagent/blob/v1.0.1/docs/architecture/configuration-and-compilation.md#oci-skill-delivery
# Usage: scripts/build-skills.sh <out-dir>
source "$(dirname "$0")/lib.sh"
need git; need go
OUT="${1:?usage: $0 <out-dir>}"
# shellcheck disable=SC1091
source "$ROOT/skills/pstack.env"

src="$(mktemp -d)"; trap 'rm -rf "$src"' EXIT
log "Fetching pstack-claude @ $PSTACK_COMMIT"
git -C "$src" init -q
git -C "$src" fetch -q --depth 1 "$PSTACK_REPO" "$PSTACK_COMMIT"
git -C "$src" checkout -q FETCH_HEAD

rm -rf "$OUT"; mkdir -p "$OUT"
manifest() { # name version description repository
  cat >"$OUT/$1/plugin.json" <<JSON
{
  "\$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "$1",
  "version": "$2",
  "description": "$3",
  "repository": "$4",
  "license": "MIT"
}
JSON
}
for p in pstack pstack-principles; do
  mkdir -p "$OUT/$p/skills"
  cp "$src"/LICENSE* "$src/NOTICE-skills.md" "$OUT/$p/"
done
for d in "$src"/plugins/pstack/skills/*/; do
  n="$(basename "$d")"
  case "$n" in principle-*) p=pstack-principles ;; *) p=pstack ;; esac
  cp -R "$d" "$OUT/$p/skills/$n"
done
for d in "$ROOT"/skills/*/skills/; do
  [[ -d "$d" ]] || continue
  p="$(basename "$(dirname "$d")")"
  [[ ! -e "$OUT/$p" ]] || { echo "skills/$p clashes with an upstream package" >&2; exit 1; }
  mkdir -p "$OUT/$p"; cp -R "$d" "$OUT/$p/skills"
  manifest "$p" 0.0.0 "agent-platform's own skills" https://github.com/dak2/agent-platform
done

# Not kept as top-level keys: the Go ADK rejects SKILL.md fields outside the Agent Skills spec,
# and the whole agent fails to start. Claude Code extensions (user-invocable, paths) move under metadata.
#   https://agentskills.io/specification
for f in "$OUT"/*/skills/*/SKILL.md; do
  awk -v file="$f" -v q="'" '
    NR == 1 && $0 == "---" { fm = 1; print; next }
    fm && $0 == "---" {
      if (n) { print "metadata:"; for (i = 1; i <= n; i++) print extra[i] }
      fm = 0; print; next
    }
    fm && /^(name|description|license|compatibility|allowed-tools):/ { known = 1; print; next }
    fm && /^metadata:/ { print "metadata already set in " file > "/dev/stderr"; exit 1 }
    fm && /^[a-zA-Z][a-zA-Z0-9_-]*:/ {
      k = $0; sub(/:.*/, "", k); v = substr($0, length(k) + 2); sub(/^ +/, "", v); gsub(q, q q, v)
      extra[++n] = "  " k ": " q v q; known = 0; next
    }
    fm && !known { print "multi-line extension key in " file > "/dev/stderr"; exit 1 }
    { print }
' "$f" >"$f.tmp"
  mv "$f.tmp" "$f"
done

manifest pstack "$(cat "$src/VERSION")" "pstack workflows by Lauren Tan, Claude port by Michael Denyer, at $PSTACK_COMMIT" "$PSTACK_REPO"
manifest pstack-principles "$(cat "$src/VERSION")" "pstack principle-* skills, at $PSTACK_COMMIT" "$PSTACK_REPO"
cp "$src"/LICENSE* "$src/NOTICE-skills.md" "$OUT/"

# Not build-time mtimes: fixed ones keep the image digest reproducible, so CI can check the pin.
find "$OUT" -exec touch -h -d @0 {} +

log "Checking $OUT against skills/kagent.yaml"
(cd "$ROOT" && SKILLS_TREE="$(cd "$OUT" && pwd)" go test ./agents -run TestSkillsTree -count=1 -v)
