#!/usr/bin/env bash
# Applies .github/rulesets/main.json to the repo's ruleset of the same name. Dry run (diff) unless --apply.
# Not Terraform: one ruleset does not justify another tool and state file.
# https://docs.github.com/en/rest/repos/rules#update-a-repository-ruleset
source "$(dirname "$0")/lib.sh"
need gh; need jq

REPO="${GITHUB_REPOSITORY:-dak2/agent-platform}"
FILE="$ROOT/.github/rulesets/main.json"
apply=false
[[ "${1:-}" == "--apply" ]] && apply=true

# Not compare raw JSON: GitHub adds ids and links, and orders rules its own way.
norm='{name, target, enforcement, conditions, bypass_actors: (.bypass_actors | sort_by(.actor_type, .actor_id)), rules: (.rules | sort_by(.type))}'

name="$(jq -r .name "$FILE")"
id="$(gh api "repos/$REPO/rulesets" --jq ".[] | select(.name == \"$name\") | .id")"

if [[ -z "$id" ]]; then
  log "no ruleset '$name' on $REPO: would create it"
  $apply || exit 0
  gh api -X POST "repos/$REPO/rulesets" --input "$FILE" --jq '.html_url'
  exit 0
fi

if diff -u <(gh api "repos/$REPO/rulesets/$id" | jq -S "$norm") <(jq -S "$norm" "$FILE"); then
  log "ruleset '$name' ($id) matches $FILE"
  exit 0
fi
$apply || { log "dry run: rerun with --apply to update ruleset $id"; exit 0; }
gh api -X PUT "repos/$REPO/rulesets/$id" --input "$FILE" --jq '.html_url'
