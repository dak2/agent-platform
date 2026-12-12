#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need docker; need kubectl; need jq; need curl

# Not checked at the end: run before 02/03, it half-applied and left no EndpointSlice or ScrapeConfig.
{ kubectl -n kagent get modelconfig && kubectl -n telemetry get scrapeconfig; } >/dev/null 2>&1 \
  || { echo "Run 02-observability.sh and 03-kagent.sh first (or scripts/up.sh)." >&2; exit 1; }

MODEL="${LOCAL_LLM_MODEL:-qwen3.5:9b}"
PORT=11434
GPU_EXPORTER="${LOCAL_LLM_GPU_EXPORTER:-1}"
GPU_EXPORTER_PORT=9835

if ! command -v nvidia-smi >/dev/null || ! nvidia-smi >/dev/null 2>&1; then
  cat >&2 <<'EOF'
nvidia-smi does not work. Install the NVIDIA driver, then re-run.
  RTX 50 series (Blackwell) needs the open kernel module driver, 570 or newer:
    sudo ubuntu-drivers install
    sudo reboot
EOF
  exit 1
fi
read -r GPU_NAME VRAM_MIB < <(nvidia-smi --query-gpu=name,memory.total --format=csv,noheader,nounits \
  | head -1 | awk -F', ' '{gsub(/ /,"_",$1); print $1, $2}')
log "GPU: ${GPU_NAME//_/ }, VRAM ${VRAM_MIB} MiB"
if [[ -n "${LOCAL_LLM_NUM_CTX:-}" ]]; then
  NUM_CTX="$LOCAL_LLM_NUM_CTX"
elif (( VRAM_MIB >= 15000 )); then
  NUM_CTX=65536
else
  NUM_CTX=32768
fi
log "num_ctx = $NUM_CTX (override with LOCAL_LLM_NUM_CTX in .env)"

KIND_NET_JSON="$(docker network inspect kind 2>/dev/null)" \
  || { echo "Docker network 'kind' not found. Run 01-cluster.sh first." >&2; exit 1; }
HOST_IP="$(jq -r '[.[0].IPAM.Config[] | select(.Gateway != null and (.Gateway | test("^[0-9.]+$")))][0].Gateway' <<<"$KIND_NET_JSON")"
KIND_SUBNET="$(jq -r '[.[0].IPAM.Config[] | select(.Subnet | test("^[0-9.]+/"))][0].Subnet' <<<"$KIND_NET_JSON")"
[[ "$HOST_IP" =~ ^[0-9.]+$ ]] || { echo "Could not find the IPv4 gateway of the kind network." >&2; exit 1; }
log "kind network $KIND_SUBNET, host IP $HOST_IP"

if ! command -v ollama >/dev/null; then
  log "Install Ollama (official install.sh, creates ollama.service)"
  curl -fsSL https://ollama.com/install.sh | sh
fi

log "Configure ollama.service to listen on the kind network only"
# Not 0.0.0.0: Ollama has no auth, so the LAN and the tailnet must not reach it.
# Not $ in ExecStartPre: systemd would expand it.
sudo mkdir -p /etc/systemd/system/ollama.service.d
sudo tee /etc/systemd/system/ollama.service.d/10-agent-platform.conf >/dev/null <<EOF
[Unit]
After=docker.service
Wants=docker.service

[Service]
Environment="OLLAMA_HOST=${HOST_IP}:${PORT}"
Environment="OLLAMA_CONTEXT_LENGTH=${NUM_CTX}"
Environment="OLLAMA_FLASH_ATTENTION=1"
Environment="OLLAMA_KV_CACHE_TYPE=q8_0"
Environment="OLLAMA_KEEP_ALIVE=30m"
Environment="OLLAMA_NUM_PARALLEL=1"
Environment="OLLAMA_MAX_LOADED_MODELS=1"
ExecStartPre=/usr/bin/timeout 60 /bin/sh -c 'until ip -4 addr | grep -q "inet ${HOST_IP}/"; do sleep 1; done'
Restart=always
RestartSec=5
EOF
sudo systemctl daemon-reload
sudo systemctl enable ollama >/dev/null
sudo systemctl restart ollama

export OLLAMA_HOST="http://${HOST_IP}:${PORT}"
for _ in $(seq 1 30); do curl -fsS "$OLLAMA_HOST/api/version" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "$OLLAMA_HOST/api/version" >/dev/null \
  || { echo "Ollama does not answer at $OLLAMA_HOST. See: journalctl -u ollama -n 50" >&2; exit 1; }

if command -v ufw >/dev/null && sudo ufw status | grep -q "Status: active"; then
  log "ufw: allow the kind network to reach ${PORT}/tcp"
  sudo ufw allow from "$KIND_SUBNET" to "$HOST_IP" port "$PORT" proto tcp comment 'kind -> ollama' >/dev/null
  if [[ "$GPU_EXPORTER" == 1 ]]; then
    sudo ufw allow from "$KIND_SUBNET" to "$HOST_IP" port "$GPU_EXPORTER_PORT" proto tcp comment 'kind -> gpu exporter' >/dev/null
  fi
fi

log "Pull $MODEL"
ollama pull "$MODEL"
if ! ollama show "$MODEL" 2>/dev/null | grep -qiw tools; then
  echo "!! $MODEL does not list the tools capability. kagent agents call tools, so pick a model that has it." >&2
fi

log "Call it once to check that it loads on the GPU"
curl -fsS "$OLLAMA_HOST/api/chat" -d "$(jq -n --arg m "$MODEL" --argjson c "$NUM_CTX" \
  '{model:$m, stream:false, options:{num_ctx:$c}, messages:[{role:"user",content:"Reply with OK."}]}')" \
  | jq -r '"reply: \(.message.content | gsub("\\s+";" ") | .[0:60])  (\(.eval_count) tokens, \((.eval_count / (.eval_duration / 1e9)) | floor) tok/s)"'
ollama ps
if ollama ps | grep -q "CPU"; then
  echo "!! Part of the model runs on the CPU (not enough VRAM). Lower LOCAL_LLM_NUM_CTX or use a smaller model." >&2
fi

apply_prompts
log "Apply the Service, ModelConfig and scribe"
kubectl apply -f "$ROOT/agents/local-llm.yaml"

log "EndpointSlice: ollama.llm.svc -> $HOST_IP:$PORT"
kubectl apply -f - <<EOF
apiVersion: discovery.k8s.io/v1
kind: EndpointSlice
metadata:
  name: ollama-host
  namespace: llm
  labels:
    kubernetes.io/service-name: ollama
    endpointslice.kubernetes.io/managed-by: agent-platform
addressType: IPv4
ports:
  - name: http
    port: ${PORT}
    protocol: TCP
endpoints:
  - addresses: ["${HOST_IP}"]
    conditions:
      ready: true
EOF

log "Set the model and num_ctx on the ModelConfig"
kubectl -n kagent patch modelconfig local --type merge -p "$(jq -n --arg m "$MODEL" --arg c "$NUM_CTX" \
  '{spec:{model:$m, ollama:{options:{num_ctx:$c}}}}')"

log "Check that a pod reaches Ollama"
kubectl -n llm run ollama-check --rm -i --restart=Never --quiet --image=curlimages/curl -- \
  -fsS -m 10 "http://ollama.llm.svc.cluster.local:${PORT}/api/version" \
  || echo "!! Not reachable from the cluster. Check ufw and the Ollama bind address (journalctl -u ollama)." >&2

kubectl -n kagent wait agent/scribe --for=condition=Ready --timeout=3m \
  || kubectl -n kagent get agent/scribe -o jsonpath='{.status.conditions}'; echo

if [[ "$GPU_EXPORTER" == 1 ]]; then
  if ! command -v nvidia_gpu_exporter >/dev/null; then
    # Not DCGM exporter: it targets data center GPUs; this one reads nvidia-smi and works on GeForce.
    log "Install nvidia_gpu_exporter"
    VER="$(curl -fsSL https://api.github.com/repos/utkuozdemir/nvidia_gpu_exporter/releases/latest | jq -r .tag_name)"
    VER="${VER#v}"
    curl -fsSLo /tmp/nvidia-gpu-exporter.deb \
      "https://github.com/utkuozdemir/nvidia_gpu_exporter/releases/download/v${VER}/nvidia-gpu-exporter_${VER}_linux_$(dpkg --print-architecture).deb"
    sudo dpkg -i /tmp/nvidia-gpu-exporter.deb
  fi
  sudo mkdir -p /etc/systemd/system/nvidia_gpu_exporter.service.d
  sudo tee /etc/systemd/system/nvidia_gpu_exporter.service.d/10-agent-platform.conf >/dev/null <<EOF
[Unit]
After=docker.service
Wants=docker.service

[Service]
ExecStartPre=/usr/bin/timeout 60 /bin/sh -c 'until ip -4 addr | grep -q "inet ${HOST_IP}/"; do sleep 1; done'
ExecStart=
ExecStart=$(command -v nvidia_gpu_exporter) --web.listen-address=${HOST_IP}:${GPU_EXPORTER_PORT}
Restart=always
RestartSec=5
EOF
  sudo systemctl daemon-reload
  sudo systemctl enable nvidia_gpu_exporter >/dev/null
  sudo systemctl restart nvidia_gpu_exporter

  log "Let Prometheus pick up ScrapeConfigs, then scrape the exporter"
  helm upgrade kube-prometheus-stack prometheus-community/kube-prometheus-stack --version 75.6.1 \
    -n telemetry --reuse-values \
    --set prometheus.prometheusSpec.scrapeConfigSelectorNilUsesHelmValues=false >/dev/null
  # Not a ServiceMonitor: the operator discovers Endpoints, which a hand-written EndpointSlice does not create.
  kubectl apply -f - <<EOF
apiVersion: monitoring.coreos.com/v1alpha1
kind: ScrapeConfig
metadata:
  name: host-gpu
  namespace: telemetry
spec:
  scrapeInterval: 15s
  staticConfigs:
    - targets: ["${HOST_IP}:${GPU_EXPORTER_PORT}"]
      labels:
        job: host-gpu
EOF
fi

cat <<EOF

Done.
  Try scribe : kagent agent invoke --session \$(kagent agent session create --agent scribe -o json | jq -r .session.id) \\
                 --task "Convert this YAML to JSON: a: 1"
  Host CLI   : OLLAMA_HOST=$OLLAMA_HOST ollama ps   (every ollama command needs this OLLAMA_HOST)
  Grafana    : "Local LLM (GPU)" row in Agents Overview
EOF
