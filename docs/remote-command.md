# Remote command (intake)

Command the factory from outside the desktop: Slack, a phone, a plush toy with a microphone.
Status per part below. Nothing here has run against real Slack or the desktop yet.

## Shape

```
Slack (Socket Mode, dials out) ──┐
Phone: Slack app now, web later ─┼─► intake (host, user service) ─► queue (1 worker)
Plush toy: ESP32 → Whisper ──────┘        │ owner check + source policy      │
                                          ▼                                  ▼
                                   reply in the same thread ◄── orchestrator run -kind K (task on stdin)
                                                                             │
                                                                  kagent MCP 127.0.0.1:8083
```

intake is a thin front end. All control (loop rounds, routing, merge) stays in the Go orchestrator
([orchestrator.md](orchestrator.md)); intake only checks who is asking and from where, then runs
`orchestrator run`.

## Why not kagent A2A directly

kagent exposes each agent over A2A at `kagent-controller:8083/api/a2a/<namespace>/<agent>/`
([docs](https://kagent.dev/docs/kagent/examples/a2a-agents)). Sending outside commands there would:

- skip the orchestrator, so P1–P6 ([formal-spec.md](formal-spec.md)) would not apply;
- need auth that the endpoint does not have (same as `:8083/mcp`).

So intake calls the orchestrator, and `:8083` stays on `127.0.0.1`.

## Rules

| Rule | Where |
|---|---|
| Only owners can command, checked before parsing so non-owners never see help. Empty owner list = nobody (default deny) | `intake.Owner` |
| No inbound port on the desktop for Slack (Socket Mode dials out) | `cmd/intake` |
| Web only through `tailscale serve`; the backend listens on `127.0.0.1` | Planned |
| Voice never starts a loop alone: `build` from voice needs a tap on Slack or the phone | `intake.Decide` |
| Irreversible steps (merge, release, delete) are not commands at all. If added, they need a confirm tap and are never accepted from voice | Decided |
| One job at a time; a full queue answers "Busy" | `intake.Queue` |

Source policy (`internal/intake/intake.go`, table-tested):

| Source | Reply-only kinds (design, review, research, critique, write) | `build` |
|---|---|---|
| slack | run | run (opens a PR at most; humans merge) |
| web | run | run |
| voice | run | confirm |
| other | deny | deny |

## Slack (built, Unverified on real Slack)

Command syntax, in a DM to the app or as a mention in a channel it was invited to:

```
build add a --json flag to kagent-chat
research what changed in kagent 1.0.1
help
```

The reply goes to the same thread: "Queued", then the result (answer, PR URL, or escalation reason).

- Socket Mode needs an app-level token (`xapp-`, scope `connections:write`) and a bot token (`xoxb-`).
  Bot scopes: `app_mentions:read`, `chat:write`, `im:history`. Manifest: [slack/manifest.yaml](../slack/manifest.yaml).
  https://docs.slack.dev/apis/events-api/using-socket-mode/
- Every envelope is acked first, then handled. Retries are de-duplicated by channel + ts.
- Bot posts, edits and other message subtypes are ignored.
- Owners are Slack member IDs in `FACTORY_SLACK_OWNERS`.
- Commands split at the first whitespace, including newlines and the full-width space (U+3000).
- `GITHUB_TOKEN` comes from `.env` or `gh auth token` at start: `build` waits for CI on the private repo.
- Client: [slack-go](https://github.com/slack-go/slack) `v0.29.0` (newer releases need Go 1.26).

Setup:

1. api.slack.com/apps → Create New App → From a manifest → paste `slack/manifest.yaml` → install.
2. Basic Information → App-Level Tokens → add one with `connections:write`.
3. `gh auth login` on the desktop (or set `GITHUB_TOKEN`). Put both tokens and your member ID (profile → ⋯ → Copy member ID) in `.env`.
4. `./scripts/10-intake.sh` (after `08`, which starts the MCP forward and enables linger).

## Phone

- Now: the Slack mobile app. Nothing else to build.
- Planned: a small web page served by intake on `127.0.0.1:8090`, published with
  `tailscale serve`. Owner = the `Tailscale-User-Login` header. Serve strips that header from incoming
  requests and sets it only for tailnet users, not tagged devices, so a request without it is denied.
  https://tailscale.com/kb/1312/serve

## Plush toy (Proposed)

| Part | Choice | Status |
|---|---|---|
| Board | ESP32-S3 with I2S MEMS mic and a push-to-talk button | Proposed |
| Transport | HTTP POST of a WAV clip to the desktop on the home LAN, with a per-device token | Proposed |
| Speech to text | `whisper.cpp` server on the host GPU, next to Ollama | Proposed |
| Commands | Transcript enters intake as source `voice`; `build` waits for a Slack tap | Rule built |
| Reply | Slack thread first; speaker TTS later | Proposed |

- Not Tailscale on the board: there is no official Tailscale client for ESP32, so the device stays
  on the LAN and the token is its identity.
- A stolen or replayed token can only queue reply-only questions or ask the owner to confirm a build.
- Unverified: Whisper and `qwen3.5:9b` together fit in 12 GB VRAM. Fallback: Whisper on CPU with a
  small model.

## Open items

| # | Check | If it fails |
|---|---|---|
| 1 | intake connects to real Slack and answers a DM and a mention | Fix manifest scopes or event types |
| 2 | A `build` run from Slack ends with a PR link in the thread | Debug with `journalctl --user -u intake` and the orchestrator JSON |
| 3 | Socket Mode reconnects after the hourly refresh (slack-go handles it) | Add a supervisor restart |

intake reads the whole `.env` through `EnvironmentFile`, so it also sees provider keys it does not
need. Split the file if that matters.
