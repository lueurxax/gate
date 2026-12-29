#!/bin/bash
# Checks the iPhone app in a simulator against a real server on this computer.
#
#   scripts/app-check.sh
#     runs every test of ios/GateUITests but the one that needs Apple.
#   scripts/app-check.sh testApproveTen testAgents
#     runs only these. The build stays in ios/build.
#   SIMULATOR=UDID scripts/app-check.sh testAgents
#     uses this simulator and doesn't delete it. That saves a minute.
#   APNS=~/apns-sandbox scripts/app-check.sh
#     runs the tests of notifications and sends these through Apple, with the
#     key AuthKey_ID.p8 from this folder. It must be a key for the sandbox.
#
# The server, its PostgreSQL and the simulator are started for this run and
# deleted at the end, also when the script fails or is interrupted. All tests
# take about five minutes. Every test has a person of its own. When the tests are
# over, the script checks the database: the server must have done what the
# app has shown.
#
# Pictures of the screens are left in ios/build/screens.
#
# Needs curl, python3, Go, Docker and Xcode with an iOS simulator.
set -euo pipefail
cd "$(dirname "$0")/.."
all=$(sed -n 's/.*func \(test[A-Za-z]*\)().*/\1/p' ios/GateUITests/GateUITests.swift)
apns=${APNS:+$(ls "$APNS"/AuthKey_*.p8)}
if [ -n "$apns" ]; then all=$(grep -E 'Push|Extension' <<< "$all"); else all=$(grep -v Extension <<< "$all"); fi
tests=${*:-$all}
for test in $tests; do
  grep -qx "$test" <<< "$all" || { echo "there is no $test, only:" $all >&2; exit 2; }
done
name=gate-app-check-$(date +%H%M%S)-$$ # of the container and of the simulator
work=$(mktemp -d "${TMPDIR:-/tmp}/gate-app-check.XXXXXX")
passed=''

say() { printf '%3ds  %s\n' "$SECONDS" "$*"; }
fail() { say "FAILED: $*"; exit 1; }

# Everything here was started by this script: the shell knows its processes, and
# the container and the simulator have the name of this run.
cleanup() {
  trap '' INT TERM HUP QUIT PIPE # nothing stops it halfway, not even a closed output
  set +e
  [ -n "$passed" ] || say "cleaning up"
  exec 2>> "$work/cleanup.log"
  kill $(jobs -pr)
  wait
  docker rm -f -v "$name" >/dev/null
  xcrun simctl delete "$name" >/dev/null
  if [ -z "$passed" ]; then
    say "the logs are in $work"
    exit 1
  fi
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP QUIT

json() { python3 -c "import json,sys; v=json.load(sys.stdin); print($1)"; }
within() { # within SECONDS WHAT COMMAND...
  local end=$((SECONDS + $1)) what=$2
  shift 2
  until "$@"; do
    [ "$SECONDS" -lt "$end" ] || fail "$what"
    sleep 0.3
  done
}
sql() { docker exec "$name" psql -U postgres -v ON_ERROR_STOP=1 -qAtc "$1"; }
# serve PORT runs the server and gives it the key for Apple, if there is one.
serve() {
  if [ -n "$apns" ]; then
    APNS_KEY=$(< "$apns") APNS_KEY_ID=$(basename "${apns#*AuthKey_}" .p8)
    export APNS_KEY APNS_KEY_ID APNS_TEAM_ID=R859U8DTY9 APNS_TOPIC=xax.Gate APNS_ENVIRONMENT=sandbox
  fi
  LISTEN_ADDR=127.0.0.1:$1 exec "$work/gate" serve
}
# xcode ACTION... works on the project with the simulator of this run. It only
# runs in the background, and exec makes $! the process to stop.
xcode() {
  exec xcodebuild "$@" -project ios/Gate.xcodeproj -scheme Gate -destination "id=$udid" -derivedDataPath ios/build -quiet
}

# All at the same time: each of these takes a while.
udid=${SIMULATOR:-}
[ -n "$udid" ] || udid=$(xcrun simctl create "$name" "iPhone 17" 2> "$work/create.log") || fail "no simulator: $(cat "$work/create.log")"
xcrun simctl bootstatus "$udid" -b > "$work/boot.log" 2>&1 & boot=$!
xcode build-for-testing > "$work/build.log" 2>&1 & build=$!
docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=gate -p 127.0.0.1::5432 postgres:18.7-alpine > "$work/db.log" 2>&1 & db=$!
go build -o "$work/gate" ./cmd/gate & binary=$!

wait "$db" || fail "PostgreSQL does not start: $(cat "$work/db.log")"
within 60 "PostgreSQL does not start" docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres
wait "$binary" || fail "the server does not build"
port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
url=http://localhost:$port
export DATABASE_URL="postgres://postgres:gate@$(docker port "$name" 5432/tcp)/postgres?sslmode=disable" PUBLIC_URL=$url
serve "$port" > "$work/server.log" 2>&1 & server=$!
within 20 "the server does not start, see server.log" grep -q '"msg":"listening"' "$work/server.log"
say "the server runs on $url"

# person NAME creates a person with the agent "mac" and prints its token.
person() {
  local code
  code=$("$work/gate" invite --name "$1" | sed -n 's/^gate:.*code=//p')
  printf 'Authorization: Bearer %s\n' "$(printf '{"code":"%s","platform":"ios"}' "$code" | curl -fsS "$url/api/v1/login" -d @- | json 'v["token"]')" > "$work/phone"
  curl -fsS "$url/api/v1/agents" -H "@$work/phone" -d '{"slug":"mac","description":""}' | json 'v["token"]'
}
export TEST_RUNNER_GATE_SERVER=$url TEST_RUNNER_GATE_SENDER
TEST_RUNNER_GATE_SENDER=$(person Anya)
only=()
for test in $tests; do
  person "$test" > /dev/null
  slug=$(tr '[:upper:]' '[:lower:]' <<< "$test")
  [ "$test" != testWhatExtensionShows ] || { person unknown; person silent; } > /dev/null
  export "TEST_RUNNER_GATE_LINK_$test=$("$work/gate" invite --for "$slug" | grep '^gate:')"
  only+=("-only-testing:GateUITests/GateUITests/$test")
done

wait "$build" || fail "the app does not build: $(grep -E '(^|: )error:' "$work/build.log" | sort -u | head -5)"
say "the app is built"
wait "$boot" || fail "the simulator does not start: $(cat "$work/boot.log")"
say "the simulator runs"
xcrun simctl uninstall "$udid" xax.Gate # it has to ask about notifications again

# A new simulator connects to Apple only a minute after its start. An app that
# asks for its push token before that gets none, not even when it asks again.
online() {
  [ -n "$(xcrun simctl spawn "$udid" log show --last 5m --style compact \
    --predicate 'process == "apsd" AND eventMessage CONTAINS "Received public token"' 2>/dev/null | grep 'apsd\[')" ]
}
if [ -n "$apns" ] && [ -z "${SIMULATOR:-}" ]; then
  within 180 "the simulator does not connect to Apple" online
  say "the simulator is connected to Apple"
fi

# apple delivers what the real servers of Apple would: a notification for every
# new message to the people of the push tests. simctl doesn't start the
# extension of the app, so the text and the buttons are there from the beginning.
# In testFailureIsTold the message is gone by then: its id is made up.
apple() {
  while sleep 0.5; do
    sql "update messages m set notified_at = now()
      from agents a join participants p on p.id = a.participant_id, agents b join participants q on q.id = b.participant_id
      where a.id = m.sender_id and b.id = m.recipient_id and q.slug ~ 'push|told' and m.state = 'pending' and m.notified_at is null
      returning json_build_object('message_id', case when q.slug ~ 'told' then gen_random_uuid() else m.id end,
        'aps', json_build_object('category', 'MESSAGE', 'sound', 'default',
        'badge', (select count(*) from messages w where w.recipient_id = b.id and w.state = 'pending'),
        'alert', json_build_object('title', p.name || ' · ' || a.slug, 'body', m.summary)))" |
      while read -r push; do xcrun simctl push "$udid" xax.Gate - <<< "$push"; done
  done
}
[ -n "$apns" ] || apple > "$work/apple.log" 2>&1 &
xcode test-without-building "${only[@]}" -collect-test-diagnostics never -resultBundlePath "$work/tests.xcresult" > "$work/tests.log" 2>&1 & run=$!
# The phone of the last test gets the notifications of two other people as soon
# as they have a message, the second time from a server that it doesn't know.
if [[ $tests = *testWhatExtensionShows* ]]; then
  for person in unknown silent; do
    waits="select count(*) from messages m join agents a on a.id = m.recipient_id join participants p on p.id = a.participant_id where p.slug = '$person'"
    while [ "$(sql "$waits")" = 0 ]; do
      kill -0 "$run" 2>/dev/null || break 2 # the test has failed before that
      sleep 0.3
    done
    if [ "$person" = silent ]; then
      kill "$server"
      wait "$server" || true
      serve 0 > "$work/server2.log" 2>&1 &
    fi
    sql "do \$\$ declare token text; begin
      update phones set push_service = null, push_token = null where push_token is not null returning old.push_token into token;
      update phones set push_service = 'apns-sandbox', push_token = token
        where participant_id = (select id from participants where slug = '$person');
    end \$\$"
  done
fi
wait "$run" && failed='' || failed=1

rm -rf ios/build/screens
xcrun xcresulttool export attachments --path "$work/tests.xcresult" --output-path "$work/files" > /dev/null
xcrun xcresulttool get test-results tests --path "$work/tests.xcresult" > "$work/tests.json"
python3 - "$work" "$tests" <<'PY' || failed=1
import json, os, shutil, sys

work, wanted = sys.argv[1], sys.argv[2].split()
os.makedirs("ios/build/screens")
for test in json.load(open(work + "/files/manifest.json")):
    for file in test["attachments"]:
        if file["exportedFileName"].endswith(".png"):
            name = file["suggestedHumanReadableName"].split("_")[0]
            shutil.copy(f"{work}/files/{file['exportedFileName']}", f"ios/build/screens/{name}.png")

passed = []
def walk(node, test):
    if node["nodeType"] == "Test Case":
        test = node["name"].removesuffix("()")
        print(f"      {test}: {node['result']}, {node.get('duration', '')}")
        if node["result"] == "Passed":
            passed.append(test)
    if node["nodeType"] == "Failure Message":
        print(f"      {test}: {node['name']}")
    for child in node.get("children", []):
        walk(child, test)
for node in json.load(open(work + "/tests.json"))["testNodes"]:
    walk(node, "")
sys.exit(sorted(passed) != sorted(wanted))
PY
[ -z "$failed" ] || fail "the tests have not passed"
say "the tests have passed"

# check TEST SQL EXPECTED looks at what the server has done for the person of a test.
check() {
  [[ " $(echo $tests) " = *" $1 "* ]] || return 0
  local got
  got=$(sql "with me as (select id from participants where slug = lower('$1')),
    received as (select m.*, c.status from messages m join conversations c on c.id = m.conversation_id
      where recipient_id in (select id from agents where participant_id = (select id from me)))
    select $2")
  [ "$got" = "$3" ] || fail "$1: the database says \"$got\" and not \"$3\""
}
check testJoinAndStay "count(*) from phones where revoked_at is null and participant_id = (select id from me)" 1
check testApproveTen "string_agg(distinct state || ' ' || decided_via, ', ') || ' ' || count(*) from received" "approved bulk 11"
check testRejectAsksFirst "string_agg(state || ' ' || status, ', ' order by created_at) from received" "rejected rejected, pending open"
check testReadWholeMessage "string_agg(state || ' ' || decided_via, ', ' order by created_at) from received" "approved bulk, approved single, approved single"
check testApproveFromPush "string_agg(state || ' ' || decided_via, ', ' order by created_at) from received" "approved bulk, approved push"
check testFailureIsTold "string_agg(state, ', ') from received" "pending"
check testRejectFromPushAsksFirst "string_agg(state || ' ' || status, ', ' order by created_at) from received" "pending open, rejected rejected"
check testWhatExtensionShows "string_agg(distinct state, ', ') || ' ' || count(*) from received" "pending 4"
check testAgents "string_agg(slug || case when revoked_at is null then '' else ' revoked' end, ', ' order by slug) from agents where participant_id = (select id from me)" "mac, mac-mini revoked"
passed=1
say "PASSED"
