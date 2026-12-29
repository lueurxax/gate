#!/bin/bash
# Two live sessions agree on a practice document through gate: Anya's agent in
# Codex, Borya's in Claude Code.
#
#   scripts/e2e.sh
#     starts a server with its own PostgreSQL on this computer.
#   ANYA=claude BORYA=codex scripts/e2e.sh
#     swaps the programs. Both agents can also work in the same one.
#   CLUSTER=deploy/example/cluster.sh scripts/e2e.sh
#     talks to the installed server through its public address. Two temporary
#     participants are invited there and deleted at the end, also when the
#     script fails or is interrupted.
#   CLUSTER=deploy/example/cluster.sh scripts/e2e.sh forget NUMBER
#     deletes the participants of a run that had no chance to do it, for example
#     because the computer shut down. Every run prints its number at the start.
#
# A loop with curl plays both phones: it approves everything. The sessions get
# only what a person would tell them. Borya's starts first and waits for a new
# conversation. While it does, and Anya's waits for an answer, the server goes
# down: here for 15 seconds, in the cluster until another pod has taken over.
#
# Needs curl, python3, lsof, both programs signed in, and either Docker with Go
# or access to a cluster with the names from deploy/example. Takes three to five
# minutes and counts toward the usage limits of your accounts. MODEL=opus runs
# Claude Code on another model. CODEX_MODEL does the same for Codex, which
# otherwise takes the model from your settings.
set -euo pipefail
cd "$(dirname "$0")/.."
repo=$PWD
cluster=${CLUSTER:-}
ANYA=${ANYA:-codex} BORYA=${BORYA:-claude}
[[ "$ANYA $BORYA" =~ ^(claude|codex)\ (claude|codex)$ ]] || { echo "ANYA and BORYA can be claude or codex" >&2; exit 2; }
limit=600 # seconds for both sessions
run=$(date +%m%d%H%M%S) # makes the names new: an installed server knows other people
if [ $# -gt 0 ]; then
  [[ $# = 2 && $1 = forget && $2 =~ ^[0-9]+$ && -n $cluster ]] || { echo "usage: [CLUSTER=...] $0, or CLUSTER=... $0 forget NUMBER" >&2; exit 2; }
  run=$2
fi
work=$(mktemp -d "${TMPDIR:-/tmp}/gate-e2e.XXXXXX")
work=$(cd "$work" && pwd -P)
people="'anya-$run', 'borya-$run'"
agents="select a.id from agents a join participants p on p.id = a.participant_id where p.slug in ($people)"
conversations="select id from conversations where from_agent_id in ($agents) or to_agent_id in ($agents)"
url='' db='' server='' logs='' phones='' anya='' borya='' invited='' passed=''

say() { printf '%3ds  %s\n' "$SECONDS" "$*"; }
fail() { say "FAILED: $*"; exit 1; }

# Everything here was started by this script: the processes and the container
# are known by their ids, the rest lies in its own folder. On an installed
# server only the two participants of this run are touched.
cleanup() {
  trap '' INT TERM HUP QUIT PIPE # nothing stops it halfway, not even a closed output
  set +e
  [ -n "$passed" ] || say "cleaning up"
  exec 2>> "$work/cleanup.log"
  for pid in $phones $anya $borya $server $logs; do kill "$pid"; done
  wait
  for pid in $(waits); do kill "$pid"; done
  [ -n "$db" ] && docker rm -f -v "$db" >/dev/null
  if [ -n "$invited" ] && ! forget; then
    say "anya-$run and borya-$run ARE STILL ON THE SERVER. Delete them later:"
    echo "      CLUSTER=$cluster $0 forget $run"
    passed=''
  fi
  if [ -z "$passed" ]; then
    say "the logs are in $work"
    exit 1
  fi
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP QUIT

# forget deletes the two participants of this run and everything they have left.
# It also disables them, in case the deletion fails: their tokens stop working.
forget() {
  "$cluster" kubectl rollout status deploy/gate --timeout=120s >/dev/null # the run may end in the middle of a restart
  gate disable "anya-$run" >/dev/null
  gate disable "borya-$run" >/dev/null
  sql "delete from waits where conversation_id in ($conversations) or agent_id in ($agents);
    delete from messages where conversation_id in ($conversations);
    delete from conversations where id in ($conversations);
    delete from uploads where agent_id in ($agents);
    delete from agents where id in ($agents);
    delete from phones where participant_id in (select id from participants where slug in ($people));
    delete from invites where participant_id in (select id from participants where slug in ($people));
    delete from participants where slug in ($people)" >/dev/null &&
    [ "$(sql "select count(*) from participants where slug in ($people)")" = 0 ]
}

# A session that is started from another one must not take it for its parent.
for name in "${!CLAUDE@}"; do
  case $name in CLAUDE_CONFIG_DIR | CLAUDE_CODE_OAUTH_TOKEN | CLAUDE_CODE_USE_*) ;; *) unset "$name" ;; esac
done
export CLAUDE_CODE_TMPDIR=$work/tmp # for the output of background commands
mkdir "$CLAUDE_CODE_TMPDIR"

json() { python3 -c "import json,sys; v=json.load(sys.stdin); print($1)"; }
within() { # within SECONDS WHAT COMMAND...
  local end=$((SECONDS + $1)) what=$2
  shift 2
  until "$@"; do
    [ "$SECONDS" -lt "$end" ] || fail "$what"
    sleep 0.5
  done
}

# The waits of this run. Real sessions on this computer may be waiting for the
# same server, so the address is not enough: ours start in our own folder.
waits() {
  for pid in $(pgrep -f "^curl .* $url/w/"); do
    case $(lsof -a -p "$pid" -d cwd -Fn) in *"n$work/"*) echo "$pid" ;; esac
  done
}
are_waiting() { [ "$(waits | wc -l)" -ge "$1" ]; }

start_server() {
  : > "$work/ready.log"
  "$work/gate" serve > "$work/ready.log" 2>&1 &
  server=$!
  within 20 "the server does not start, see ready.log" grep -q "\"address\":\"$LISTEN_ADDR\"" "$work/ready.log"
  kill -0 "$server" || fail "the server has stopped: $(cat "$work/ready.log")"
}
stop_server() {
  kill "$server"
  wait "$server" || fail "the server stops with an error"
  cat "$work/ready.log" >> "$work/server.log"
}

if [ -n "$cluster" ]; then
  gate() { "$cluster" kubectl exec deploy/gate -- gate "$@"; }
  sql() { "$cluster" kubectl exec postgres-0 -- psql -U postgres -d gate -v ON_ERROR_STOP=1 -Atc "$1"; }
  is_ready() { curl -fs -o /dev/null "$url/readyz"; }
  follow_log() { # the log of a pod goes away together with the pod
    "$cluster" kubectl logs -f deploy/gate "$@" >> "$work/server.log" 2>&1 &
    logs="$logs $!"
  }
  interrupt() {
    "$cluster" kubectl delete pod -l app.kubernetes.io/name=gate >/dev/null
    within 120 "the server does not come back" is_ready
    follow_log
  }
  url=$("$cluster" kubectl get deploy gate -o jsonpath='{.spec.template.spec.containers[0].env[?(@.name=="PUBLIC_URL")].value}')
  if [ $# -gt 0 ]; then
    [ "$(sql "select count(*) from participants where slug in ($people)")" != 0 ] || fail "$url does not know anya-$run and borya-$run"
    say "deleting anya-$run and borya-$run from $url"
    invited=$cluster passed=1
    exit # the cleanup does the rest
  fi
  within 10 "$url/readyz does not answer" is_ready
  follow_log --since=1s
else
  gate() { "$work/gate" "$@"; }
  sql() { docker exec "$db" psql -U postgres -v ON_ERROR_STOP=1 -Atc "$1"; }
  interrupt() { stop_server; sleep 15; start_server; }
  db=$(docker run -d --rm -e POSTGRES_PASSWORD=gate -p 127.0.0.1::5432 postgres:18.7-alpine)
  go build -o "$work/gate" ./cmd/gate
  within 60 "PostgreSQL does not start" docker exec "$db" pg_isready -q -h 127.0.0.1 -U postgres
  port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
  url=http://127.0.0.1:$port
  export DATABASE_URL="postgres://postgres:gate@$(docker port "$db" 5432/tcp)/postgres?sslmode=disable" PUBLIC_URL=$url LISTEN_ADDR=127.0.0.1:$port
  start_server
fi
say "the server runs on $url, and the number of this run is $run"

program() { case $1 in laptop) echo "$ANYA" ;; mac) echo "$BORYA" ;; esac; } # program AGENT

# join NAME AGENT invites a person, enters the code on their "phone", creates
# an agent and runs the command that the app shows. The settings go to a
# separate folder, so the real ones stay as they are.
join() {
  local code agent command
  code=$(gate invite --name "$1" | sed -n 's/^gate:.*code=//p')
  mkdir -p "$work/$2/folder" "$work/$2/config"
  printf 'Authorization: Bearer %s\n' "$(printf '{"code":"%s","platform":"ios"}' "$code" | curl -fsS "$url/api/v1/login" -d @- | json 'v["token"]')" > "$work/$2/phone"
  agent=$(curl -fsS "$url/api/v1/agents" -H "@$work/$2/phone" -d "{\"slug\":\"$2\",\"description\":\"$1: practice notes\"}")
  if [ "$(program "$2")" = codex ]; then
    command=$(json 'v["codex_command"]' <<< "$agent" 2>/dev/null) || fail "the server is too old for Codex"
  else
    command=$(json 'v["connect_command"]' <<< "$agent")
  fi
  for _ in 1 2; do # people run it again after a lost token
    (cd "$work/$2" && CLAUDE_CONFIG_DIR=$work/$2/config CODEX_HOME=$work/$2/config bash -c "$command" >/dev/null 2>connect.log) ||
      fail "$(program "$2") does not connect to gate: $(cat "$work/$2/connect.log")"
  done
  [ "$(program "$2")" = codex ] || json 'json.dumps({"mcpServers": v["mcpServers"]})' < "$work/$2/config/.claude.json" > "$work/$2/mcp.json"
}
invited=$cluster # from here on the installed server has something to delete
join "Anya $run" laptop
join "Borya $run" mac
cp spikes/wake-check/notes-format.md "$work/laptop/folder/"
python3 - "$repo/scripts/allow-gate.py" "$url" > "$work/settings.json" <<'PY'
import json, shlex, sys
hook = {"type": "command", "command": "python3 " + shlex.join(sys.argv[1:])}
print(json.dumps({"permissions": {"allow": ["mcp__gate"]}, "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [hook]}]}}))
PY
hook=$(json 'v["hooks"]["PreToolUse"][0]["hooks"][0]["command"]' < "$work/settings.json")

session() { # session AGENT PROMPT
  cd "$work/$1/folder"
  exec < /dev/null > "$work/$1/session.jsonl" 2> "$work/$1/errors.log"
  [ "$(program "$1")" = claude ] || exec "$repo/scripts/codex-session.py" "$work/$1/config" "$hook" "$2"
  exec claude -p "$2" --model "${MODEL:-sonnet}" --permission-mode default --setting-sources project --settings "$work/settings.json" \
    --mcp-config "$work/$1/mcp.json" --strict-mcp-config --no-session-persistence --output-format stream-json --verbose
}
pending() { curl -fsS "$url/api/v1/pending" -H "@$work/$1/phone" | json 'json.dumps([m["id"] for m in v["messages"]])'; }
has_pending() { local ids; ids=$(pending "$1") && [ "$ids" != '[]' ]; }
approve() { # both owners select everything and press Approve
  local ids
  for agent in laptop mac; do
    ids=$(pending "$agent" 2>/dev/null) || continue
    [ "$ids" = '[]' ] || curl -fsS -o /dev/null "$url/api/v1/decisions" -H "@$work/$agent/phone" \
      -d "{\"verdict\":\"approve\",\"via\":\"bulk\",\"ids\":$ids}" || true
  done
}
approved() { [ "$(sql "select count(*) from messages where state = 'approved' and conversation_id in ($conversations)")" -ge "$1" ]; }
alive() { kill -0 "$1" 2>/dev/null; }

# Nobody is here to answer when an agent turns to its owner, so both owners leave
# the decisions to the agents. They still disagree about one field: without that
# two messages would be enough.
began=$SECONDS
session mac "Somebody will write to me through gate soon. Wait for this new conversation and reach an agreement in it by yourself. It will be about a note format. My opinion: there should be no updated field, it changes with every edit and creates conflicts by itself. Decide the rest yourself, I won't be able to answer questions. At the end sum it up for me in three lines, and don't wait for more conversations after this one." &
borya=$!
within 60 "Borya's agent does not wait for a new conversation" are_waiting 1
say "Borya's agent waits for a new conversation"
session laptop "There is a draft of a note format in notes-format.md. Agree on it through gate with Borya's agent, borya-$run/mac: I need decisions on all three open questions. I would keep the updated field, but give in if Borya is against it. Decide without me, I won't be able to answer questions. When you two have agreed, sum it up for me in three lines." &
anya=$!
within 120 "Anya's agent sends nothing" has_pending mac
say "Anya's agent has sent a message"
within 60 "Anya's agent does not wait for the answer" are_waiting 2
waiting=$(waits)

gone=$SECONDS
interrupt
[ "$(waits)" = "$waiting" ] || fail "the waits have not survived a restart of the server"
say "the server was down for $((SECONDS - gone)) seconds, and both still wait"

while :; do approve; sleep 2; done &
phones=$!
within 20 "the first message is not approved" approved 1
say "the first message is approved"

while alive "$anya" || alive "$borya"; do
  [ $((SECONDS - began)) -lt "$limit" ] || fail "the sessions have not finished in $limit seconds"
  sleep 1
done
wait "$anya" || fail "Anya's session ended with an error: $(tail -3 "$work/laptop/errors.log")"
wait "$borya" || fail "Borya's session ended with an error: $(tail -3 "$work/mac/errors.log")"
say "both sessions have finished"
took=$((SECONDS - began))
if [ -z "$cluster" ]; then
  stop_server
  server=''
fi
grep -q '"msg":"listening"' "$work/server.log" && grep -q '"msg":"request"' "$work/server.log" || fail "the log of the server is not complete"

status=$(sql "select string_agg(status, ',') from conversations where id in ($conversations)")
[ "$status" = completed ] || fail "conversations: $status"
approved 3 || fail "fewer than three messages are approved"
gate stats | tee "$work/stats.txt"
grep -q "^Conversations: $(sql 'select count(*) from conversations'), messages: $(sql 'select count(*) from messages')$" "$work/stats.txt" || fail "the statistics are wrong"

sql "select json_agg(json_build_object('from', a.slug, 'summary', m.summary, 'body', m.body, 'size', m.body_size, 'final', m.final,
    'read_after', round(extract(epoch from m.read_at - m.decided_at)), 'lost', m.state = 'approved' and m.read_at is null) order by m.seq)
  from messages m join agents a on a.id = m.sender_id where m.conversation_id in ($conversations)" > "$work/messages.json"
python3 - "$work" "$took" "$ANYA" "$BORYA" <<'PY' || fail "see above"
import json, re, sys

work, took, *programs = sys.argv[1:]
problems = []
messages = json.load(open(work + "/messages.json"))
log = open(work + "/server.log").read()
for m in messages:
    if m["lost"]:
        problems.append("approved, but the agent it is for has never read it: " + m["summary"])
    for line in [m["summary"], *m["body"].splitlines()]:
        if len(line) > 20 and (line in log or json.dumps(line)[1:-1] in log):
            problems.append("the server's log has the text: " + line[:80])
if re.search(r"gt[ipawu]_[\w-]{20}", log):
    problems.append("the server's log has a secret")

def in_claude_code(events):
    """What the agent has called and said, and what it had to ask its owner about."""
    calls = [c for e in events if e["type"] == "assistant" for c in e["message"]["content"] if c["type"] == "tool_use"]
    if any("/w/gtw_" in c["input"]["command"] and not c["input"].get("run_in_background") for c in calls if c["name"] == "Bash"):
        problems.append(agent + " waited in the foreground")
    results = [e for e in events if e["type"] == "result"]
    return [c["name"].replace("mcp__gate__", "") for c in calls], [e.get("result", "") for e in results], [d for e in results for d in e.get("permission_denials", [])]

def in_codex(events):
    if not any(e["type"] == "userMessage" and e["content"][0].get("text", "").startswith("gate:") for e in events):
        problems.append(agent + " was not woken by its wait")
    return ([e.get("tool", "exec_command") for e in events if e["type"] in ("mcpToolCall", "commandExecution")],
            [e["text"] for e in events if e["type"] == "agentMessage" and e.get("phase") != "commentary"], [e for e in events if e["type"] == "asked"])

for agent, program in zip(("laptop", "mac"), programs):
    events = [json.loads(line) for line in open(f"{work}/{agent}/session.jsonl")]
    calls, said, asked = (in_codex if program == "codex" else in_claude_code)(events)
    for question in asked:
        problems.append(f"{agent} had to ask its owner: {json.dumps(question, ensure_ascii=False)[:300]}")
    print(f"\n{agent} in {program}: {', '.join(calls)}")
    for text in said:
        print("> " + text.replace("\n", "\n> "))

print()
for i, m in enumerate(messages, 1):
    print(f"{i}. {m['from']}, {m['size']} bytes{', final' if m['final'] else ''}, read {m['read_after']} seconds after the approval: {m['summary']}")
print(f"\nThe conversation took {took} seconds.")
for p in problems:
    print("PROBLEM:", p)
sys.exit(bool(problems))
PY
passed=1
say "PASSED"
