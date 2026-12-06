# 公式ドキュメントとの照合結果（2026-12-06）

照合先: kagent 1.0.1 公式ドキュメント（https://kagent.dev/docs/kagent/latest/）、xAI / Meta Model API / Gemini API の公式ドキュメント。
実機では何も動かしていない。

## 直したところ

| ファイル | 内容 |
|---|---|
| `observability/otel-collector-values.yaml` | `spanmetrics` は公式に無い。公式の `signal_to_metrics`（`gen_ai.invoke_agent.duration` を作る）と `transform/harness_native_genai` に置き換え、公式設定を土台にした。追加は memory_limiter と、LLM 呼び出し・ツール呼び出しの 2 指標だけ（★印） |
| `observability/dashboards/*` | `traces_span_metrics_*`（ms）→ `gen_ai_invoke_agent_duration_seconds_*`（秒）。エラーは `error_type`。スパン名は `invoke_agent <agent>`（空白区切り）。トークンはメトリクスが無いので Tempo の表に変更。conductor/router は `service.name` で絞る |
| `observability/loki-values.yaml` | 公式 values に揃えた（selfMonitoring 無効、memberlist、分散コンポーネントの replicas: 0 を追加） |
| `agents/harness.yaml` | `workload.image` の digest が公式（`d3b1151d…`）と違っていた。任意項目なので削除し、リリース同梱のイメージを使う |
| `agents/orchestration.yaml` | `invoke_agent` の `agent` は文字列ではなく `{namespace, name}`。conductor の systemPrompt に正しい引数の形を書いた |
| `bin/kagent-chat` | `create_session` に文字列の agent を渡していた。公式の例どおり `invoke_agent`（初回は `agent:{namespace,name}`、以後は `session_id`）にし、応答の `structuredContent.session_id` を保存。`X-User-Id` の既定を `admin@kagent.dev` に |
| `scripts/03-kagent.sh`, `.env.example` | `OPENAI_API_KEY=dummy` をやめ、`kagent install --provider Anthropic` |
| `scripts/05-smoke-test.sh` | Tempo の service 名（1.0 は Agent ごと）、Prometheus の例を修正。conductor の invoke に `--timeout 10m`（既定 5m） |
| `README.md`, `CONTEXT.md` | 上に合わせて更新。「プロンプトがトレースに載る」は誤り（既定は載らない、ツールの引数・返り値は常に載る）を修正 |

## 確認できた（変更なし）

1. OTel Collector chart 0.172.0、`otlp_grpc` / `otlp_http` / `delta_to_cumulative` の名前は公式どおり
2. Helm chart: Tempo 1.16.0 / Loki 6.24.0 / kube-prometheus-stack 75.6.1 / OTel Collector 0.172.0 / kagent 1.0.1 / Substrate 1.0.0 は公式 OTel stack ガイドと一致
3. `kagent/telemetry-values.yaml`（`config.telemetry` / `config.runtimeDefaults.telemetry` / `controller.metrics.serviceMonitor.prometheusServiceAccount`）、Substrate の `otel.endpoint` / `otel.traces.samplingRatio`
4. AgentTemplate の `systemPrompt` / `modelConfig.name` / `tools[].mcp.server.{kind,name}` / `tools[].mcp.tools` / `tools[].subAgent.{name,description,templateRef}`、Agent の `template.ref` / `harnessRef`、Harness の `kagent` / `substrate.workerPoolRef` / `snapshotPolicy.location`、RemoteMCPServer の `protocol: STREAMABLE_HTTP` / `timeout`
5. ModelConfig: Anthropic（`anthropic.promptCaching` あり）、Gemini（`provider: Gemini` + `gemini: {}`）、xAI（`provider: OpenAI` + `openAI.baseUrl: https://api.x.ai/v1`、公式 xAI ページと同じ）、Meta（`https://api.meta.ai/v1` は Meta 公式 Quickstart、`muse-spark-1.3` も存在）。`grok-4.7` / `gemini-3.8-flash` も各社ドキュメントに存在
6. kind: k8s 1.37 以上必須（PodCertificateRequest / ClusterTrustBundle が GA）、kind v0.32.0 以上、`kindest/node:v1.37.0`
7. router の subAgent は公式どおり「引き渡し型・結果は戻らない・1 段」。専門家側は Agent が無くても良い
8. conductor の egress: kagent は束ねた RemoteMCPServer のホストを Actor の許可リストに自動で入れる（公式 Egress control）。公式の自作 MCP サーバー例も `http://…svc.cluster.local` なので、追加設定なしで通る想定
9. `kagent agent session create -o json | jq '.session.id'`、`kagent agent invoke --session --task`

## 実機でしか確かめられないもの

CONTEXT.md の「未確認」に 5 点を残した（★追加の Collector 指標、conductor の入れ子呼び出し、スパン属性名、Muse の OpenAI 互換の細部、Gemini 3.8 の thought signature）。
