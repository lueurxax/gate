#!/bin/bash
# Creates the passwords of the database, once. The database takes them only at
# its first start, so an existing Secret must stay as it is.
set -euo pipefail
cluster=$(dirname "$0")/cluster.sh

existing=$("$cluster" kubectl get secret gate-database --ignore-not-found -o name)
if [ -n "$existing" ]; then
	echo "secret/gate-database exists, nothing to do"
	exit
fi

admin=$(openssl rand -hex 24)
app=$(openssl rand -hex 24)
# sslmode=disable: messages go to the database as plain text. On one node they
# don't leave it. If you have more and don't trust the network between them,
# encrypt that network.
# pool_max_conns: otherwise the server may open one connection for every
# processor of the node, and postgres.yaml allows 20 in all.
#
# printf is a part of the shell, so the passwords show up neither in the list of
# processes nor on the disk. kubectl prints only the name of the Secret.
printf '{"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "gate-database"}, "stringData": {
	"admin-password": "%s", "app-password": "%s", "url": "postgres://gate:%s@postgres:5432/gate?sslmode=disable&pool_max_conns=10"}}' \
	"$admin" "$app" "$app" | "$cluster" kubectl create -f -
