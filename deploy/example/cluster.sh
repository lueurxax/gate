#!/bin/bash
# Runs kubectl or helm in the cluster that GATE_CONTEXT names and in the
# namespace "gate". The current context is never used, because it may belong to
# another cluster:
#
#   export GATE_CONTEXT=my-cluster # see "kubectl config get-contexts"
#   deploy/example/cluster.sh kubectl get pods
#   deploy/example/cluster.sh helm list
#
# If the context is in a kubeconfig of its own, name that file in KUBECONFIG.
set -euo pipefail

if [ -z "${GATE_CONTEXT:-}" ]; then
	echo "set GATE_CONTEXT to the context of your cluster, see: kubectl config get-contexts" >&2
	exit 2
fi

case ${1:-} in
kubectl) shift; exec kubectl --context "$GATE_CONTEXT" --namespace gate "$@" ;;
helm) shift; exec helm --kube-context "$GATE_CONTEXT" --namespace gate "$@" ;;
esac
echo "usage: $0 kubectl|helm ..." >&2
exit 2
