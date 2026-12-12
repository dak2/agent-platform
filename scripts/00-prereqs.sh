#!/usr/bin/env bash
# OS parts here (apt, sysctl); every CLI comes from flake.nix, pinned by flake.lock.
# Not Nix for Docker: the daemon, its group and the kernel settings belong to Ubuntu's systemd.
source "$(dirname "$0")/lib.sh"

command -v nix >/dev/null || {
  echo "Install Nix first: https://nixos.org/download/#nix-install-linux" >&2
  exit 1
}
. /etc/os-release
[[ "$ID" == ubuntu ]] || { echo "Ubuntu only (found $ID)" >&2; exit 1; }
# Not left to kind: kubelet 1.37 refuses cgroup v1, and kind reports only a kubeadm timeout.
# https://kubernetes.io/docs/concepts/architecture/cgroups/#check-cgroup-version
[[ "$(stat -fc %T /sys/fs/cgroup)" == cgroup2fs ]] || { echo "cgroup v2 required (kubelet 1.37 refuses v1)" >&2; exit 1; }

# Not get.docker.com: it installs whatever is latest. Pinned apt version from Docker's repo instead.
# https://docs.docker.com/engine/install/ubuntu/#install-using-the-repository
DOCKER_PKG="5:${DOCKER_VERSION}-1~ubuntu.${VERSION_ID}~${VERSION_CODENAME}"
CONTAINERD_PKG="${CONTAINERD_VERSION}~ubuntu.${VERSION_ID}~${VERSION_CODENAME}"
DOCKER_KEY_FPR=9DC858229FC7DD38854AE2D88D81803C0EBFCD88

pkg_version() { dpkg-query -W -f='${Version}' "$1" 2>/dev/null || true; }
if [[ "$(pkg_version docker-ce)" != "$DOCKER_PKG" || "$(pkg_version containerd.io)" != "$CONTAINERD_PKG" ]]; then
  log "Installing Docker Engine $DOCKER_VERSION, containerd $CONTAINERD_VERSION"
  sudo apt-get update -q
  sudo apt-get install -y -q ca-certificates curl gnupg
  key="$(mktemp)"
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o "$key"
  fpr="$(gpg --show-keys --with-colons "$key" | awk -F: '/^fpr/ {print $10; exit}')"
  [[ "$fpr" == "$DOCKER_KEY_FPR" ]] || { echo "Docker apt key fingerprint mismatch: $fpr" >&2; exit 1; }
  sudo install -Dm644 "$key" /etc/apt/keyrings/docker.asc
  # Not kept: get.docker.com writes docker.list, and apt warns on every run when both name the repo.
  sudo rm -f /etc/apt/sources.list.d/docker.list
  sudo tee /etc/apt/sources.list.d/docker.sources >/dev/null <<EOF
Types: deb
URIs: https://download.docker.com/linux/ubuntu
Suites: $VERSION_CODENAME
Components: stable
Signed-By: /etc/apt/keyrings/docker.asc
EOF
  sudo apt-get update -q
  sudo apt-get install -y -q --allow-downgrades --allow-change-held-packages \
    "docker-ce=$DOCKER_PKG" "docker-ce-cli=$DOCKER_PKG" "containerd.io=$CONTAINERD_PKG"
  # Not left to unattended-upgrades: a daemon bump under a running cluster must be a reviewed version change.
  sudo apt-mark hold docker-ce docker-ce-cli containerd.io >/dev/null
fi

# Not `id -nG "$USER"`: it reads /etc/group, so it passes before the new group reaches this login.
if ! id -nG | grep -qw docker; then
  sudo usermod -aG docker "$USER"
  # Not "open a new terminal": desktop terminals inherit the old login session's groups.
  echo "Added you to the docker group. It applies only to a new login session:"
  echo "  log out of the desktop completely (or reboot), log back in, then rerun this script."
  echo "  To continue in this terminal only: newgrp docker, then rerun."
  exit 0
fi

# Not default inotify limits: many kind pods exhaust them.
log "Raising inotify limits"
sudo tee /etc/sysctl.d/99-kind.conf >/dev/null <<'EOF'
fs.inotify.max_user_watches = 524288
fs.inotify.max_user_instances = 512
EOF
sudo sysctl --system >/dev/null

# Not `nix profile install`: an out-link is a GC root tied to this checkout's flake.lock, and lib.sh finds it.
# https://nix.dev/manual/nix/latest/command-ref/new-cli/nix3-build
log "Building pinned CLIs from flake.lock into $TOOLS"
mkdir -p "$(dirname "$TOOLS")"
nix --extra-experimental-features 'nix-command flakes' build "$ROOT#default" --out-link "$TOOLS"
cp "$ROOT/flake.lock" "$TOOLS.flake.lock"
PATH="$TOOLS/bin:$PATH"

docker version --format 'docker {{.Server.Version}}'
kind version
kagent version
helm version --short
log "OK"
