# agent-platform — 経緯と決定事項

ソフトウェアファクトリー構築の一部として、Ubuntu デスクトップ 1 台に複数の AI エージェントの実行基盤を作る。
このファイルは、設計の経緯・決定・未確認事項を引き継ぐためのメモ（2026-12-05〜06 の会話から作成）。

## 目的

- Ubuntu デスクトップで複数のエージェントを常時動かす基盤を作る
- 基盤は kagent + Kubernetes。状態は OpenTelemetry + Grafana で監視する
- エージェントは Claude / Gemini / Grok bot / Muse の 4 体
- 監視画面は Desktop 以外のデバイスのブラウザから見たい
- エージェント同士を連携させたい（指揮役が他を呼んで統合する）
- Rex（Superlogical）や Orca（stablyai）などのターミナルから受付役を呼びたい

## 決定事項

| 項目 | 決定 | 理由・補足 |
|---|---|---|
| k8s | kind（`kindest/node:v1.37.0`）1 ノード | kagent 1.0 は k8s 1.37+ 必須 |
| kagent | 1.0.1（CLI の評価用インストール経路） | 1.0 は 0.x と互換なし（API は `api.kagent.dev/v1alpha3`）。常用するなら外部 PostgreSQL の Helm 経路へ移行 |
| エージェント実行 | Harness `kagent-native` を 4 体で共有 | kagent 標準の Go ランタイム、gVisor サンドボックス |
| モデル | claude: Anthropic `claude-sonnet-5-5` / gemini: Gemini `gemini-3.8-flash` / grok-bot: xAI `grok-4.7` / muse: Meta `muse-spark-1.3` | xAI と Meta は kagent の provider 一覧に無いので OpenAI 互換（baseUrl）で接続 |
| scribe (5th agent) | Ollama `qwen3.5:9b` on the host GPU (RTX 5070 Ti, 12GB confirmed), num_ctx 32K. Simple processing and docs. See docs/local-llm.md | Free and offline |
| 監視 | OTel Collector → Tempo（トレース）/ Loki（ログ）/ Prometheus（メトリクス）→ Grafana | kagent 1.0 の設定キーは `config.telemetry.*`。Substrate のトレースは全件（samplingRatio 1.0） |
| ダッシュボード | 「Agents Overview」を ConfigMap で自動登録 | エージェント別のリクエスト・エラー・p50/p95、モデル別呼び出し、トークン、実行トレース、ログ、委譲回数 |
| ブラウザ（Desktop） | kind の extraPortMappings で Grafana=localhost:3000、Prometheus=localhost:9090 | port-forward 不要、127.0.0.1 のみ |
| ブラウザ（別デバイス） | Tailscale serve で tailnet 内だけに HTTPS 公開 | 外出先からも可、ポート開放不要。代替案: LAN 限定公開、Cloudflare Tunnel + Access |
| 連携 A: conductor | Claude。kagent controller の MCP（`:8083/mcp`）の `invoke_agent` で他 4 体を呼び、結果を統合 | 結果を受け取って統合できる。ただしクラスタ内から使う構成は公式例に無い |
| 連携 B: router | Claude。公式の `subAgent` バインディングで gemini / grok-bot / muse に引き渡し | 公式機能。ただし引き渡し型で結果は戻らない、1 段のみ |
| ターミナルから | MCP を `127.0.0.1:8083` に常時フォワード（systemd）＋ `kagent-chat` CLI ＋ Claude Code に MCP 登録 | Rex / Orca はペインで CLI を動かすだけなので、どちらからでも呼べる |
| 公開範囲 | 実機で動くまで private、動いたら public 予定 | 秘密情報はリポジトリに入っていない（`.env` は gitignore） |
| 置き場所 | `~/Dev/Sources/agent-platform` | |

## 構成ファイル

```
README.md                         手順・構成・注意点
.env.example                      API キー、Grafana パスワード、バージョン
kind-config.yaml                  kind（ポート 3000 / 9090 を 127.0.0.1 に）
scripts/00〜08                    前提ツール → クラスタ → 監視 → kagent → エージェント → 疎通 → ブラウザ → 別デバイス公開 → ターミナル連携
observability/                    Tempo / Loki / kube-prometheus-stack / OTel Collector の values、ダッシュボード
kagent/telemetry-values.yaml      kagent → OTel
agents/modelconfigs.yaml          4 モデル
agents/harness.yaml               共通の実行環境
agents/agents.yaml                4 体の AgentTemplate + Agent
agents/orchestration.yaml         conductor / router
bin/kagent-chat                   ターミナルから Agent と会話する CLI
systemd/kagent-mcp-forward.service  MCP の常時フォワード
```

## 未確認（実機で最初に見るところ）

2026-12-06 に kagent 1.0.1 の公式ドキュメント（kagent.dev/docs/kagent/latest）と照合済み。詳細は REVIEW.md。
ドキュメントで確認できた: Helm chart バージョン、OTel Collector のコンポーネント名、`config.telemetry.*`、
AgentTemplate / Agent / Harness / ModelConfig / RemoteMCPServer / subAgent のフィールド名、xAI の書き方、
kind v0.32+ / k8s 1.37+、MCP ツール名と `invoke_agent` の引数・応答。

実機でしか確かめられないもの:

1. **★追加した Collector の 2 指標**（`IsMatch(span.name, ...)` を使う signal_to_metrics）が起動時に通るか。通らなければ外す（公式部分だけで動く）
2. **conductor → controller MCP**: egress の自動許可は公式記載どおりだが、Actor から `kagent-controller:8083` への実通信と、MCP 内で更に Session を起こす入れ子呼び出しは公式例に無い
3. `generate_content` / `execute_tool` スパンに `gen_ai.request.model` / `gen_ai.tool.name` / `gen_ai.usage.*` 属性が載るか（ダッシュボードのモデル別・ツール別・トークン表）
4. Muse Spark（Meta Model API）が kagent の OpenAI クライアントの送る `tools` / `tool_choice` / 会話履歴を 400 にしないか
5. kagent ランタイム（Go ADK）が `gemini-3.8-flash` の thought signature 要件に対応しているか

## 次にやること

1. `~/Dev/Sources/agent-platform` に置いて private リポジトリに push
2. `00`〜`05` を実行し、上の未確認事項を潰す
3. エージェント 4 体の役割（systemPrompt）を決める
4. 動いたら public 化（gitleaks、LICENSE、動作確認バージョンを README に）
