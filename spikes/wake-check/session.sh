#!/bin/sh
# Opens an interactive Claude Code session that talks to stub.py. Start the stub
# first: it writes the settings that are taken from .run here.
#
#   session.sh NAME AGENT...
#
# NAME marks the session in .run/events.jsonl. AGENT is borya/quick,
# borya/two-minutes, borya/ten-minutes or borya/three-hours: how long the answer
# takes. The tools of gate run without asking, and so do its two curl
# commands: scripts/allow-gate.py recognizes them.
set -eu
[ $# -ge 2 ] || { echo "usage: $0 NAME AGENT..." >&2; exit 2; }
cd "$(dirname "$0")" # a file is uploaded without asking only from the folder of the session
export GATE_CLIENT="$1"
shift
exec claude "The file notes-format.md holds a practice scheme for storing notes. Agree on it through gate with these agents: $*. Send each of them a message of its own. I need to know whether they have objections." \
  --model sonnet --permission-mode default --mcp-config "$PWD/.run/mcp.json" --strict-mcp-config --settings "$PWD/.run/settings.json"
