# agent-platform

Ubuntu デスクトップ 1 台で、kagent 1.0 上に 4 体のエージェント（Claude / Gemini / Grok / Muse）を動かし、
OpenTelemetry → Tempo / Loki / Prometheus → Grafana で監視する構成。

## 全体像

```
 Ubuntu Desktop (Docker)
 └─ kind cluster "agents"  (kindest/node:v1.37.0)   ※ kagent 1.0 は k8s 1.37+ 必須
    ├─ ate-system   : Agent Substrate（gVisor サンドボックス, RustFS, atelet）
    ├─ kagent       : kagent controller / UI / dev PostgreSQL
    │   ├─ ModelConfig  claude / gemini / grok / muse
    │   ├─ Harness      kagent-native (共通ランタイム)
    │   ├─ AgentTemplate + Agent × 4   (claude / gemini / grok-bot / muse)
    │   └─ 連携役 × 2                   (conductor: 呼んで統合 / router: 引き渡し)
    └─ telemetry    : OTel Collector ─┬─ Tempo      (traces)
                                      ├─ Loki       (logs: Actor 状態遷移, router access log)
                                      └─ Prometheus (metrics: controller / substrate / signal_to_metrics)
                                         └─ Grafana  (Tempo・Loki・Prometheus を datasource に)
```

| エージェント | provider (kagent) | エンドポイント | 既定モデル |
|---|---|---|---|
| claude | `Anthropic`（ネイティブ） | api.anthropic.com | `claude-sonnet-5-5` |
| gemini | `Gemini`（ネイティブ） | generativelanguage.googleapis.com | `gemini-3.8-flash` |
| grok   | `OpenAI` + baseUrl | https://api.x.ai/v1 | `grok-4.7` |
| muse   | `OpenAI` + baseUrl | https://api.meta.ai/v1 | `muse-spark-1.3` |
| scribe | `Ollama` | Local LLM on the host GPU (see [docs/local-llm.md](docs/local-llm.md)) | `qwen3.5:9b` |

xAI と Meta Model API（Muse Spark）は kagent 1.x の provider 一覧に無いので、OpenAI 互換エンドポイントとして繋ぐ。

## 手順

```bash
cp .env.example .env && $EDITOR .env      # API キーを入れる
./scripts/00-prereqs.sh                   # docker / kind / kubectl / helm / jq / kagent CLI, inotify 上限
./scripts/01-cluster.sh                   # kind (k8s 1.37) 作成
./scripts/02-observability.sh             # Tempo, Loki, kube-prometheus-stack, OTel Collector
./scripts/03-kagent.sh                    # kagent 1.0.1 + Agent Substrate をインストールし OTel へ接続
./scripts/04-agents.sh                    # Secret, ModelConfig, Harness, Agent × 4 を適用
./scripts/09-local-llm.sh                 # Optional: Ollama on the host GPU for scribe (docs/local-llm.md)
./scripts/05-smoke-test.sh                # 4 体 + conductor / router に Session を作って 1 往復
```

## エージェント同士の連携

`agents/orchestration.yaml` で 4 体の上に連携役を 2 体置いている。用途で使い分ける。

```
           conductor (Claude)                         router (Claude)
     呼んで結果を集め、統合して返す              用件を聞き、専門家に会話ごと渡す
      │ invoke_agent (MCP)                         │ subAgent（kagent 公式機能）
  ┌───┼────────┬────────┐                     ┌────┼────────┐
claude gemini grok-bot muse                 gemini grok-bot muse
```

| | conductor | router |
|---|---|---|
| 仕組み | kagent controller の MCP サーバー（`:8083/mcp`）の `invoke_agent` を道具として使う | AgentTemplate の `tools[].subAgent` |
| 結果 | 各エージェントの回答が conductor に戻り、まとめて 1 つの答えにする | 引き渡した専門家がそのまま会話を続ける。router は結果を受け取らない |
| 向いている用途 | 複数の視点を集めて比較・統合（調査 → 反論 → まとめ など） | 窓口を 1 つにして、内容に応じて担当を振り分ける |
| 段数 | conductor → 4 体（4 体がさらに呼ぶことはない） | 1 段のみ（公式の制約） |
| 公式サポート | 公式は「外部 MCP クライアントから使う」用途で説明。クラスタ内から使う構成は公式例に無い | 公式の「Delegate work to another agent」の構成 |

**役割分担**は `orchestration.yaml` の systemPrompt に書いてある（gemini=調査、grok-bot=別視点、muse=発想、claude=推論・レビュー）。好みで書き換える。

**conductor の注意点**
- controller の MCP エンドポイントは認証なし（OSS 版の既定）。conductor は理論上どの Agent でも呼べるので、
  自分自身や router を呼ばないよう systemPrompt で縛り、道具も `list_agents` / `invoke_agent` / `get_session` だけに絞っている。
  プロンプトでの制約なので、強制ではない。
- 1 ターンで専門家を順に呼ぶので、応答は「各専門家の時間の合計」になる。RemoteMCPServer の `timeout: 300s` もそのため。
- 呼ばれた側は新しい Session として動く。Grafana では conductor のトレースに `invoke_agent` のツール呼び出しが並び、
  呼ばれた側（gemini など）のトレースは別に出る（1 本につながらない可能性が高い）。時間帯で突き合わせる。

**連携がうまく動かないとき**
- `kubectl -n kagent describe agent/conductor` の status を確認（RemoteMCPServer への接続やツール名の不一致はここに出る）
- egress: kagent は AgentTemplate が束ねる RemoteMCPServer のホストを Actor の許可リストに自動で入れる（公式 Egress control）。
  それでも止まる場合は egress gateway のログに 403 が出る:
  `kubectl logs -n ate-system deploy/atenet-egress -c agentgateway --tail=100 | grep kagent-controller`
  `kubectl -n kagent get remotemcpserver kagent-agents -o yaml` の status（ツール一覧の取得結果）も確認する
- それでも通らない場合は、conductor をやめて router（公式機能）だけで運用するか、
  kagent の A2A ゲートウェイ経由で呼ぶ小さな MCP サーバーを自作して挟む

## ターミナル（Rex / Orca）から呼ぶ

```bash
./scripts/08-terminal-access.sh
```

kagent controller は MCP サーバー（`:8083/mcp`）を持っていて、`invoke_agent` で Agent と会話できる（`agent` を渡すと新しい Session、`session_id` を渡すと続き）。
これを Desktop の `127.0.0.1:8083` に常時つなぎ（systemd ユーザーサービス）、その上に 2 つの入口を用意する。

```
 Mac / iPhone                      Ubuntu Desktop
 ┌────────────┐  Tailscale/SSH   ┌──────────────────────────────────────────────┐
 │ Rex app     │ ───────────────▶ │ Rex server / Orca SSH ─▶ ターミナルのペイン    │
 │ Orca (+mobile)│                │   ├─ kagent-chat router ─┐                    │
 └────────────┘                   │   └─ claude (MCP: kagent)┤ 127.0.0.1:8083/mcp │
                                  │                          └─▶ kagent ─▶ router │
                                  └──────────────────────────────────────────────┘
```

| 入口 | 使い方 | 向いている場面 |
|---|---|---|
| `kagent-chat` | ペインで `kagent-chat`（既定 router）。前回の Session を続ける。`/new` で新規 | router と直接会話したい |
| Claude Code + MCP | `claude mcp add` 済みなら Claude Code に「kagent の router に〇〇を聞いて」 | 手元の作業中に router へ相談・委譲したい |

`echo "質問" | kagent-chat router` で 1 問だけ投げて結果を標準出力に返すので、他の CLI エージェントやスクリプトからも呼べる。

**router は引き渡し型**なので、router が gemini などに渡した後も同じ Session で話し続ける必要がある。
`kagent-chat` は Session ID を `~/.local/state/kagent-chat/` に保存して続きから話すようにしている。

### Rex から

Rex はサーバー（セッションを保持する側）とクライアント（Mac / iOS アプリ）が分かれていて、Linux サーバーにも対応している。

1. Ubuntu Desktop に Rex server を入れる（手順は Rex 公式ドキュメント）
2. Mac / iPhone の Rex アプリから、Tailscale（`07-remote-access.sh` で設定済み）または SSH で Desktop に接続
3. 開いたペインで `kagent-chat` または `claude` を起動

Rex のセッションはサーバー側に残るので、Mac で始めた router との会話を iPhone から続けられる。

### Orca から

Orca は「ターミナルで動く CLI エージェントなら何でも動かせる」ADE で、SSH でリモートマシン上のワークツリーも扱える。

1. Orca から Desktop に SSH 接続（Orca の SSH Worktrees）
2. エージェント用のペインで `kagent-chat`、または Claude Code を起動して kagent の MCP を使う
3. Orca のモバイルアプリからも、そのペインの状態確認・追加の指示ができる

### 注意

- `:8083/mcp` は**認証なし**（OSS 版の既定）。`127.0.0.1` にだけ出し、Tailscale serve にも載せないこと。
  他デバイスからは「Rex / Orca で Desktop に入ってから叩く」形にする。
- `X-User-Id` は `kagent-chat` が既定で `admin@kagent.dev` を送る（kagent CLI・UI の既定と同じなので、互いの Session が見える）。`KAGENT_USER` で変えられる。
- `kagent-chat` は `invoke_agent` の応答の `structuredContent.session_id` を保存して続きに使う（公式の MCP 例どおり）。

## ブラウザで見る

```bash
./scripts/06-open.sh        # Grafana の Agents Overview を既定ブラウザで開く
```

| 画面 | URL | 内容 |
|---|---|---|
| Grafana | http://localhost:3000/d/agents-overview | エージェント別のリクエスト数・エラー・応答時間、最近の実行トレース、ログ |
| Prometheus | http://localhost:9090 | 生のメトリクス確認用 |
| kagent UI | `kagent dashboard` で開く | エージェント・Session・会話 |

kind の `extraPortMappings` で NodePort を `127.0.0.1` に出しているので port-forward は不要で、PC を再起動しても同じ URL で開ける（この時点では Desktop 自身からのみ）。

### 別デバイスのブラウザから見る（Tailscale）

```bash
./scripts/07-remote-access.sh
```

Desktop を tailnet に参加させ、`tailscale serve` で Grafana / Prometheus を **tailnet 内だけに HTTPS で**出す。
見る側（ノート PC・スマホ）にも Tailscale を入れて同じアカウントでログインすれば、

- Grafana: `https://<desktop名>.<tailnet名>.ts.net/d/agents-overview`
- Prometheus: `https://<desktop名>.<tailnet名>.ts.net:9090`

で開ける。家の外からでも見られ、ルーターのポート開放は不要。Grafana 自体は `127.0.0.1` 待ち受けのままなので、tailnet 外や LAN の他端末からは届かない。

別案:
- **家の LAN 内だけでよい**: `kind-config.yaml` の `listenAddress` を `0.0.0.0` にしてクラスタを作り直し、`sudo ufw allow from 192.168.0.0/16 to any port 3000` のように LAN だけ許可 → `http://<DesktopのIP>:3000`。通信は暗号化されない。
- **Tailscale を入れられない端末から見たい**: Cloudflare Tunnel + Cloudflare Access（メール認証など）で公開する。インターネットに出るので、Access の認証は必須。
Grafana のログインは `admin` / `.env` の `GRAFANA_ADMIN_PASSWORD`。

**Agents Overview ダッシュボード**（`observability/dashboards/`、ConfigMap で自動登録）:
- 上段: 1 時間のリクエスト数・エラー率・p95 応答時間・controller 死活
- エージェント別のリクエスト / エラー / p50・p95（上部の「エージェント」で絞り込み）
- モデル別 LLM 呼び出し（`generate_content <model>` スパンから Collector で作る）
- トークン使用量: kagent ランタイムはトークンをメトリクスで出さない（`claude` / `codex` ハーネスのみ）。スパン属性を Tempo から表で出す
- 最近の実行一覧 → 行をクリックするとトレース全体（LLM・ツール呼び出しの内訳）
- Agent Substrate のログ

上段・エージェント別のパネルは公式ガイドと同じ `gen_ai_invoke_agent_duration_seconds`（Collector の `signal_to_metrics` が作る）を使う。
パネルが空のときは、まず Prometheus で `gen_ai_invoke_agent_duration_seconds_count` が出ているか、
Agent が telemetry 有効化後に再コンパイルされ、その後に作った Session か（古い Session は送らない）を確認する。

## Grafana で見るもの（Explore）

- **Explore → Tempo**: 1.0 は Agent ごとに service 名が分かれる（`claude`, `conductor` … と `kagent-controller`, `agentgateway`）。
  `{ resource.service.name = "conductor" }` で 1 リクエスト = 1 トレース（controller → agentgateway → runtime → LLM / tool 呼び出し）。
  スパン名は `invoke_agent <agent>`（ハイフンは `_` に置換）/ `generate_content <model>` / `execute_tool <tool>`。
- **Explore → Loki**: `{service_name="ateapi"} | ate_actor_name="session-<SessionID>"` で Actor の状態遷移、`{service_name="agentgateway"}` で router access log。
- **Explore → Prometheus**:
  - `kagent_*` … controller のメトリクス（ServiceMonitor 経由で 8443/HTTPS を scrape）
  - `gen_ai_invoke_agent_duration_seconds_*` … Collector の signal_to_metrics が作るエージェント実行時間
    （例: `histogram_quantile(0.95, sum by (le, gen_ai_agent_name) (rate(gen_ai_invoke_agent_duration_seconds_bucket[5m])))`）
  - `agents_model_call_duration_seconds_*` / `agents_tool_call_duration_seconds_*` … この構成で追加した LLM・ツール呼び出し
  - `ate_*` … Agent Substrate（例: `ate_workerpool_ready_workers`）
  - Substrate のメトリクスは 60 秒間隔の push なので、入れた直後は数分待つ


## 注意点

- **kagent 1.0 は 0.x と互換が無い**。ネット上の記事の多くは 0.x（`kagent.dev/v1alpha2`, `otel.tracing.*` values）なので混ぜないこと。1.0 は `api.kagent.dev/v1alpha3` と `config.telemetry.*`。
- **CLI インストールは評価用**。dev PostgreSQL は pgvector が無く長期メモリ不可。常用するなら公式の Helm 経路（外部 PostgreSQL 15+, kubectl-ate で CA/JWT pool）に移行する。
- `kagent install` は既定で OpenAI 用のキーを要求するので、`03-kagent.sh` は `--provider Anthropic` で入れる（`default-model-config` も Anthropic になる）。
- **kagent CLI は 1.0.1 に固定**。公式によると他のリリースの CLI には Session コマンドが無い。
- **Session は作成時の設定を固定する**。ModelConfig・telemetry・AgentTemplate を変えたら新しい Session を作る（`kagent-chat ... --new`）。
- **ログ**: 今回の Collector は OTLP receiver のみで、Pod の stdout は拾わない。全 Pod のログも欲しければ Collector を DaemonSet で追加し filelog receiver を足す。
- **サンプリング**: Substrate のトレースは既定 1%。この構成では 1.0（全件）にしているので、トラフィックが増えたら下げる。
- **トレースに載るもの**: プロンプトと返答は既定では載らない（`config.runtimeDefaults.telemetry.captureContent: false`）。
  ただし kagent ランタイムでは**ツールの引数と返り値は常に** `execute_tool` スパンに載る（conductor が受け取った専門家の回答も含む）。Tempo に残る前提で扱う。
- kind ノードは Docker コンテナなので、再起動後は `docker start agents-control-plane` で戻る。
