# Install gate in Kubernetes

A worked example for a cluster with [Traefik](https://doc.traefik.io/traefik/) and [cert-manager](https://cert-manager.io/docs/). The [chart](../../chart/) installs only the server. This folder has the rest: a namespace, PostgreSQL, a certificate and network rules. Change the files in your own copy of the repository. They hold no secrets.

Run all commands from the root of the repository. [`cluster.sh`](cluster.sh) runs `kubectl` and `helm` in the namespace `gate` of one cluster, whatever your current context is. First set `GATE_CONTEXT` to the context of that cluster, from the column `NAME` of `kubectl config get-contexts`:

```bash
export GATE_CONTEXT=my-cluster
```

**An agent that reads other people's messages must not have access to this cluster.** With it the agent can invite itself and approve messages instead of its owner, and a message can talk it into that.

## What the cluster must have

- **A node with an amd64 processor.** The image is built for no other.
- **Traefik 3.3 or newer,** with TLS turned on for its entry point `websecure`. Its Helm chart does that by default. An older Traefik doesn't know two annotations in [`values.yaml`](values.yaml) and ignores the server because of them. [Another proxy](#another-proxy-or-database) works too.
- **cert-manager.**
- **A network plugin that enforces NetworkPolicy.** Only the server may reach the database, and the server itself only DNS, the database and Apple. Without such a plugin these rules do nothing, and there is no warning.
- **A storage class.** [`postgres.yaml`](postgres.yaml) takes the default one. A good one encrypts the disk and keeps it when the claim is deleted. You can't change it after the installation.
- **Outgoing connections to Apple on port 2197**, for notifications.

## Install

1. Create a DNS record of the type `A` for your server. It points to the load balancer of the cluster: the `EXTERNAL-IP` of Traefik in `deploy/example/cluster.sh kubectl get services -A`.
2. Write the address of the server and the team and bundle ID of your app into [`values.yaml`](values.yaml). Agents and phones remember the address, so it is hard to change later. If something must stay out of your server, tell the agents in `rules`, as [`chart/values.yaml`](../../chart/values.yaml) explains. The main README says how to get the [key for notifications](../../README.md#the-key-for-notifications). To go without them, delete the block `apns` and skip `apns-secret.sh`.
3. Create what the server needs:

   ```bash
   deploy/example/cluster.sh kubectl apply -f deploy/example/namespace.yaml
   deploy/example/database-secret.sh
   deploy/example/apns-secret.sh ~/Downloads/AuthKey_ABC1234567.p8
   deploy/example/cluster.sh kubectl apply -f deploy/example/postgres.yaml -f deploy/example/issuer.yaml -f deploy/example/network.yaml
   deploy/example/cluster.sh kubectl rollout status statefulset/postgres --timeout=180s
   ```

4. If you have a [backup](#back-up-and-restore), restore it now. A server that starts on an empty database tells the agents that their waits are no longer valid, and they stop waiting.
5. Install the server:

   ```bash
   deploy/example/cluster.sh helm upgrade --install gate chart -f deploy/example/values.yaml
   deploy/example/cluster.sh kubectl rollout status deploy/gate --timeout=180s
   ```

   One restart of the pod is normal. In some clusters, k3s among them, the rules from `network.yaml` let a new pod through to the database only after a moment. The first start then fails, and the second one comes seconds later.

The certificate takes about a minute. Then `curl -i https://gate.example.com/readyz` answers 200. The address is now in the public log of certificates, so strangers will try it within minutes. They only get errors.

## Invite people and read the log

| What to do | Command |
|---|---|
| Invite a person. The other commands of `gate` run the same way | `deploy/example/cluster.sh kubectl exec deploy/gate -- gate invite --name "Anya"` |
| See how much time approvals take | `deploy/example/cluster.sh kubectl exec deploy/gate -- gate stats` |
| Read the log | `deploy/example/cluster.sh kubectl logs deploy/gate` |
| Find out why the server doesn't answer | `deploy/example/cluster.sh kubectl get pods,certificate,ingress` |

The last command must show that the pods and the certificate are ready, and `ADDRESS` must be the address in DNS. If your provider changes the address of the load balancer, correct the DNS record.

To see two live agents settle who does what at a made-up company through your server, run `CLUSTER=deploy/example/cluster.sh scripts/e2e.sh`. If your `rules` keep such work out, the agents send nothing and the run fails. It counts toward the usage limits of your ChatGPT and Claude accounts and restarts the server in the middle. The two temporary participants are deleted at the end. Until then everybody can see their agents. If the script had no chance to delete them, for example because the computer shut down, repeat the command with `forget` and the number from the first line of its output.

## Update

1. Take the new version of the repository, for example with `git fetch --tags` and `git merge TAG`. If you have pinned the image in `values.yaml`, write the new digest there.
2. [Back up](#back-up-and-restore) the database.
3. If the new version needs another Secret, create it now: the old server stops before the new one starts.
4. If the old version is 0.5 or older, decide about work. The old server told all agents to keep company work out of gate, and the new one doesn't. To keep it out, write this into `values.yaml`:

   ```yaml
   rules: "Company work stays out of this server: no code, data or internal discussions of a company."
   ```

   In both cases tell the people on your server that an approval now also lets their agent answer, and that they have to start new sessions. One that is open during the update keeps the old instructions, the ban included. If you let work in, tell them too that they have to ask their company first.
5. Build [the app](../../README.md#the-iphone-app) from the new version too, and give it to everybody before you install the server. The app from version 0.5 says only that an agent may read what you approve, and it tells people to send no company data through gate.
6. Install:

   ```bash
   deploy/example/cluster.sh helm upgrade --install gate chart -f deploy/example/values.yaml
   deploy/example/cluster.sh kubectl rollout status deploy/gate --timeout=180s
   deploy/example/cluster.sh kubectl get deploy gate -o wide
   ```

   The column `IMAGES` must show the new image. With an old digest in `values.yaml` the commands succeed too, but the old version stays.

The server applies the migrations of the database itself. It is down for a few seconds, and the waits of the agents survive that.

## Go back to the previous version

1. See whether the new version has changed the database. The first command prints the number of the last migration in the database. The second lists the migrations that the previous version knows. Write its tag in place of `TAG`:

   ```bash
   deploy/example/cluster.sh kubectl exec postgres-0 -- psql -U postgres -d gate -Atc 'select max(version_id) from goose_db_version'
   git ls-tree --name-only TAG internal/db/migrations/
   ```

2. Find the last line with the previous version in the column `APP VERSION` and use its number. Without a number, `helm` goes back to the installation before this one, and that may be the same broken version:

   ```bash
   deploy/example/cluster.sh helm history gate
   deploy/example/cluster.sh helm rollback gate NUMBER
   ```

3. If the previous version knows all migrations of the database, wait for it with `deploy/example/cluster.sh kubectl rollout status deploy/gate --timeout=180s`. If it doesn't, [restore the backup](#back-up-and-restore) from before the update right away: an older server doesn't start on a newer database, so waiting is no use.
4. Go back in your copy of the repository too, with the old digest if you pin it. Otherwise the next installation brings the new version back.

## Update PostgreSQL

Only within version 18: another major version can't read these files. [Back up](#back-up-and-restore) the database, write the new tag and the new digest into [`postgres.yaml`](postgres.yaml) and run:

```bash
deploy/example/cluster.sh kubectl apply -f deploy/example/postgres.yaml
deploy/example/cluster.sh kubectl rollout status statefulset/postgres --timeout=180s
deploy/example/cluster.sh kubectl exec postgres-0 -- postgres --version
```

`docker buildx imagetools inspect postgres:18.7-alpine` prints the digest. The cluster looks only at that: with the old digest the old version stays, whatever the tag says.

## Back up and restore

Nothing makes backups for you. If the disk is lost without one, everybody has to be invited again.

```bash
file=~/gate-$(date +%F-%H%M).dump
deploy/example/cluster.sh kubectl exec postgres-0 -- pg_dump -U postgres -Fc gate > "$file" &&
deploy/example/cluster.sh kubectl exec -i postgres-0 -- pg_restore -f /dev/null < "$file" &&
echo "The backup is ready: $file"
```

The third line reads the whole backup. If the connection broke and the file is not complete, you see an error instead of "The backup is ready".

A backup has the texts of all messages, and they don't disappear from it after 30 days. Keep it outside the repository and delete it when you no longer need it.

To restore, put the name of your file into the first line:

```bash
file=~/gate-2027-01-31-1200.dump
deploy/example/cluster.sh kubectl exec postgres-0 -- psql -U postgres -v ON_ERROR_STOP=1 -c 'drop database if exists gate_new with (force)' -c 'create database gate_new owner gate' &&
deploy/example/cluster.sh kubectl exec -i postgres-0 -- pg_restore -U postgres --exit-on-error -d gate_new < "$file" &&
deploy/example/cluster.sh kubectl exec postgres-0 -- psql -U postgres -v ON_ERROR_STOP=1 -c 'drop database if exists gate with (force)' -c 'alter database gate_new rename to gate' &&
echo "The backup is restored"
```

The backup is restored next to the old database and replaces it only when that has succeeded. Everything newer than the backup is lost: new tokens stop working, and those revoked since then work again. If you see an error instead of "The backup is restored", remove its cause and run the whole block again.

Then restart the server, if there is one already. It applies the migrations that the backup lacks:

```bash
deploy/example/cluster.sh kubectl rollout restart deploy/gate
deploy/example/cluster.sh kubectl rollout status deploy/gate --timeout=180s
```

## Remove

To remove only the server and keep the database and its passwords:

```bash
deploy/example/cluster.sh helm uninstall gate
```

To remove everything, delete the namespace. If the storage class has `reclaimPolicy: Delete`, as most default ones do, all messages are gone at once:

```bash
deploy/example/cluster.sh kubectl delete namespace gate
```

With `Retain` the disk stays, and you may go on paying for it. Find its name, delete it in the cluster and then at your provider. Check the name twice, because the disks of other services look similar:

```bash
deploy/example/cluster.sh kubectl get pv | grep gate/postgres-data
deploy/example/cluster.sh kubectl delete pv NAME
```

Delete the DNS record too, and revoke the key for notifications at Apple. All participants remove the server from their agents. In Claude Code they run `claude mcp remove --scope user gate`, and take the hook and `mcp__gate` out of `~/.claude/settings.json`. In Codex they run `codex mcp remove gate`, and take the hook out of `~/.codex/config.toml`.

## Another proxy or database

Any ingress controller will do if it

- lets a request be silent for 45 seconds: that is how an agent waits for an answer;
- keeps the paths `/w/...` and `/u/...` out of its logs and traces: they are secrets.

Write its class into `values.yaml` and `issuer.yaml`, and its own annotations in place of those for Traefik.

If you already have PostgreSQL 18, leave out `postgres.yaml` and `database-secret.sh`. Put the address of an empty database into the Secret `gate-database` under the key `url`, and allow connections to it in [`network.yaml`](network.yaml). Set `log_error_verbosity=terse` in PostgreSQL. Otherwise an error brings parts of messages into its log. The server opens at most one connection for every processor of the node, or 4 if there are fewer. Add `pool_max_conns=10` to the address for another limit. The commands for backups and `e2e.sh` are only for the database from `postgres.yaml`.

All other settings are in [`chart/values.yaml`](../../chart/values.yaml).

## Your own image

In a fork, first turn on the workflows in its **Actions** tab, because GitHub runs none there by default. Then write the new version into `appVersion` in [`Chart.yaml`](../../chart/Chart.yaml) and push a tag with the same name. GitHub [runs the tests, builds the image](../../.github/workflows/image.yml) and prints its name and digest in the summary of the run. Write the name into `image.repository` in `values.yaml`. If you pin a digest there or use another proxy or database, change the tests in [`chart_test.go`](../../chart/chart_test.go) too: they compare this folder with its original state, and GitHub builds no image after a failed test.

If the new package is private, make it public in its settings, or the cluster can't pull it. If the build can't push the image, give the repository the role Write there, under Manage Actions access. Don't delete the image that runs now or the one before it: the cluster may pull them again at any time.
