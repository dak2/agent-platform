#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

ARCH="$(dpkg --print-architecture)"   # amd64 / arm64

if ! command -v docker >/dev/null; then
  log "Installing Docker (official convenience script)"
  curl -fsSL https://get.docker.com | sh
  sudo usermod -aG docker "$USER"
  echo "Added you to the docker group. Log out, log back in, then rerun."
  exit 0
fi

if ! command -v kind >/dev/null || ! kind version | grep -Eq 'v0\.(3[2-9]|[4-9][0-9])'; then
  log "Installing kind v0.32.0+"
  curl -fsSLo /tmp/kind "https://kind.sigs.k8s.io/dl/v0.32.0/kind-linux-${ARCH}"
  sudo install -m 0755 /tmp/kind /usr/local/bin/kind
fi

if ! command -v kubectl >/dev/null; then
  log "Installing kubectl"
  KVER="$(curl -fsSL https://dl.k8s.io/release/stable.txt)"
  curl -fsSLo /tmp/kubectl "https://dl.k8s.io/release/${KVER}/bin/linux/${ARCH}/kubectl"
  sudo install -m 0755 /tmp/kubectl /usr/local/bin/kubectl
fi

if ! command -v helm >/dev/null; then
  log "Installing helm"
  curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash
fi

command -v jq >/dev/null || sudo apt-get install -y jq

if ! command -v kagent >/dev/null || ! kagent version 2>/dev/null | grep -q "${KAGENT_VERSION#v}"; then
  log "Installing kagent CLI ${KAGENT_VERSION}"
  curl -sL https://kagent.dev/install | bash -s -- --version "${KAGENT_VERSION}"
fi

# Not default inotify limits: many kind pods exhaust them.
log "Raising inotify limits"
sudo tee /etc/sysctl.d/99-kind.conf >/dev/null <<'EOF'
fs.inotify.max_user_watches = 524288
fs.inotify.max_user_instances = 512
EOF
sudo sysctl --system >/dev/null

log "OK"
