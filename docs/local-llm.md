# Local LLM (scribe)

`scribe` is the fifth agent. It runs on a local LLM on the host GPU and handles simple, cheap work:
docs, commit messages, PR descriptions, changelogs, JSON/YAML/CSV/Markdown conversion, short summaries,
and Japanese/English translation. It refuses design, non-trivial code, debugging and security work
with `Not for scribe: <reason>. Suggest: <member>`.

conductor prefers scribe for simple text work (it costs nothing). router hands writing-only requests to it.

## Setup

```bash
./scripts/09-local-llm.sh   # after 01 and 03; uses sudo; safe to re-run
```

It:

1. Reads the GPU and VRAM with `nvidia-smi` and picks `num_ctx` (12GB: 32768, 16GB+: 65536).
2. Installs Ollama and binds it to the kind network gateway IP only (e.g. `172.18.0.1:11434`).
3. Pulls the model and checks that it loads on the GPU.
4. Points `ollama.llm.svc.cluster.local` at the host with an EndpointSlice, and applies `agents/local-llm.yaml`.
5. Optionally installs `nvidia_gpu_exporter` and a Prometheus `ScrapeConfig` for the Grafana GPU row.

Settings in `.env`: `LOCAL_LLM_MODEL`, `LOCAL_LLM_NUM_CTX`, `LOCAL_LLM_GPU_EXPORTER`.

## Design

```
Actor -> egress gateway -> ollama.llm.svc.cluster.local:11434 -> EndpointSlice -> host (kind gateway IP):11434 -> Ollama (GPU)
```

| Choice | Picked | Not picked |
|---|---|---|
| Server | Ollama on the host (systemd) | vLLM: needs more VRAM headroom for KV cache than 12GB allows. llama.cpp server: manual GGUF management. Ollama in kind: needs GPU passthrough into kind |
| Model | `qwen3.5:9b` (~6.6GB, tools + thinking, strong multilingual incl. Japanese) | 27B-class models: do not fit 12GB with a useful context |
| Context | `num_ctx` 32768, KV cache q8_0, flash attention | Ollama default 4096: tool definitions and history overflow it |
| Address | Selector-less Service + EndpointSlice | IP in an EgressPolicy: origins reject IP addresses |
| Bind | kind gateway IP | `0.0.0.0`: Ollama has no auth |

kagent adds the ModelConfig endpoint to the agent's egress allowlist, so no EgressPolicy is needed.

On the host, the `ollama` CLI needs `OLLAMA_HOST=http://<kind gateway IP>:11434` (09 prints it).

## Troubleshooting

- Not reachable from the cluster:
  `kubectl -n llm run t --rm -i --restart=Never --image=curlimages/curl -- -sS http://ollama.llm.svc.cluster.local:11434/api/version`,
  `journalctl -u ollama -n 50`, `sudo ufw status`.
- Blocked by egress: look for 403 in `kubectl logs -n ate-system deploy/atenet-egress -c agentgateway --tail=100 | grep ollama`.
  If so, create an EgressPolicy with origin `http://ollama.llm.svc.cluster.local:11434` and add it to `agent/scribe` `spec.egressPolicyRefs`.
- Bad or missing tool calls: check `ollama ps` (CONTEXT) and that `ollama show <model>` lists `tools`; try another tools model.
- Slow: `ollama ps` PROCESSOR should be `100% GPU`; lower `LOCAL_LLM_NUM_CTX`. qwen3.5 thinks by default, which adds latency.

## Not verified on hardware yet

- The egress gateway reaching the host IP through the in-cluster Service.
- `qwen3.5:9b` tool calling through kagent's Ollama provider (`05-smoke-test.sh` checks it).
- `nvidia_smi_memory_total_bytes` existing in the exporter (VRAM panel).

## References

- kagent Ollama provider: https://kagent.dev/docs/kagent/latest/setup/model-providers/ollama/
- kagent egress control: https://kagent.dev/docs/kagent/latest/about/substrate-runtime/networking-and-egress/
- kagent egress policies: https://kagent.dev/docs/kagent/latest/agents/egress-policies/
- Ollama FAQ (server env vars): https://docs.ollama.com/faq
- Ollama Linux: https://docs.ollama.com/linux
- nvidia_gpu_exporter metrics: https://github.com/utkuozdemir/nvidia_gpu_exporter/blob/main/docs/METRICS.md
