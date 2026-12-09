#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need kind; need kubectl

# Not owned by uid 70 / 10001 (PostgreSQL / RustFS): that needs sudo; hostPath ignores fsGroup, so open the leaves.
mkdir -p "$VOLUMES_DIR/postgres" "$VOLUMES_DIR/rustfs"
chmod 700 "$VOLUMES_DIR"
chmod 777 "$VOLUMES_DIR/postgres" "$VOLUMES_DIR/rustfs"

if kind get clusters | grep -qx "$CLUSTER_NAME"; then
  log "cluster '$CLUSTER_NAME' already exists"
  docker exec "$CLUSTER_NAME-control-plane" test -d /var/agent-platform/postgres ||
    echo "warning: cluster has no $VOLUMES_DIR mount; Session history dies with it. Recreate: kind delete cluster --name $CLUSTER_NAME" >&2
else
  log "Creating kind cluster '$CLUSTER_NAME' ($KIND_NODE_IMAGE), volumes in $VOLUMES_DIR"
  sed "s|\${VOLUMES_DIR}|$VOLUMES_DIR|g" "$ROOT/kind-config.yaml" |
    kind create cluster --name "$CLUSTER_NAME" --image "$KIND_NODE_IMAGE" --config /dev/stdin
fi

kubectl cluster-info --context "kind-$CLUSTER_NAME"
kubectl version | grep -i server
