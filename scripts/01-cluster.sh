#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
need kind; need kubectl

if kind get clusters | grep -qx "$CLUSTER_NAME"; then
  log "cluster '$CLUSTER_NAME' already exists"
else
  log "Creating kind cluster '$CLUSTER_NAME' ($KIND_NODE_IMAGE)"
  kind create cluster --name "$CLUSTER_NAME" --image "$KIND_NODE_IMAGE" --config "$ROOT/kind-config.yaml"
fi

kubectl cluster-info --context "kind-$CLUSTER_NAME"
kubectl version | grep -i server
