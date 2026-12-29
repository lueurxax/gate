#!/bin/bash
# Gives the cluster the key for notifications. Don't rename the file from Apple:
# its name holds the ID of the key. To replace the key, run this again and restart
# the server:
#
#   deploy/example/apns-secret.sh ~/Downloads/AuthKey_ABC1234567.p8
#   deploy/example/cluster.sh kubectl rollout restart deployment gate
set -euo pipefail
cluster=$(dirname "$0")/cluster.sh

file=${1:-}
[[ $# = 1 && -f $file && ${file##*/} =~ ^AuthKey_([A-Z0-9]+)\.p8$ ]] || { echo "usage: $0 AuthKey_ID.p8" >&2; exit 2; }
id=${BASH_REMATCH[1]}

# kubectl reads the key itself, so it doesn't show up in the list of processes.
# A usual apply would leave a second copy of it in an annotation. The answer has
# only the name of the Secret.
"$cluster" kubectl create secret generic gate-apns --from-file=key="$file" --from-literal=key-id="$id" --dry-run=client -o yaml |
	"$cluster" kubectl apply --server-side -f -
