#!/usr/bin/env python3
"""Hook for Claude Code and Codex: runs the two commands of gate without asking.

    allow-gate.py https://gate.example.com

In Claude Code it belongs to the event PreToolUse, in Codex to PermissionRequest.
Codex has to be 0.166 or newer: an older one doesn't tell the hook in which
folder a command runs.

Why not a permission rule: in Claude Code * matches spaces too, and a rule of
Codex looks only at the first words. Either would also allow a command that
sends any file to any address. Here the whole command must be the one that gate
returned, and the address your own.

A file is uploaded without asking only from the project folder, in Claude Code
also from the scratchpad of the session, and never a hidden one: nobody approves
what your agent sends, so a message from outside must not be able to talk it
into sending a key. The home folder is not a project. In a session started
there, or above it, or in a hidden folder, the hook allows no upload.

What the hook can't see:
- a secret in an ordinary file of the project, or in a copy of a file from
  another place;
- whose upload link it is. A link from a message looks like your own, and the
  file then goes to the agent that made the link;
- which project a worktree of Codex belongs to. All of them are together in
  ~/.codex/worktrees, also those of a project in a hidden folder;
- what your ~/.curlrc adds. curl obeys it in a command without -q, and one line
  there can send any file to any address.

About everything else the hook says nothing, and the program decides as usual.
"""
import json
import os
import re
import sys

ADDRESS = r"https://[A-Za-z0-9.-]+(:\d+)?|http://(localhost|127\.0\.0\.1)(:\d+)?"
SECRET = r"[A-Za-z0-9_-]{43}"
# With -q curl ignores ~/.curlrc.
WAIT = r"curl (?:-q )?-fs --retry 1000000 --retry-delay 2 --retry-all-errors --max-time 60 GATE/w/gtw_" + SECRET
# In Codex the same command then wakes the chat, with these words only.
WAKE = (r' && codex queue --thread "\$CODEX_THREAD_ID" --message "gate: '
        r'(?:something new in conversation [0-9a-f-]{36}\. Call read_conversation with after=[0-9]+'
        r'|there is a new conversation\. Call check_inbox with wait=true)\."')
# Neither the shell nor curl, which has patterns of its own, may see anything
# but a name in the path.
UPLOAD = (r"curl (?:-q )?-sS --fail-with-body -T "
          r"""(?:([\w./-]+)|'([^'{}\[\]\\\n]+)'|"([^"$`!{}\[\]\\\n]+)") GATE/u/gtu_""" + SECRET)


def is_ours(command, cwd, gate, wait, project, worktrees, scratchpad):
    wait, upload = (p.replace("GATE", re.escape(gate)) for p in (wait, UPLOAD))
    if re.fullmatch(wait, command):
        return True
    match = re.fullmatch(upload, command)
    if not match or not project or not is_project(os.path.realpath(project), worktrees):
        return False
    file = os.path.realpath(os.path.join(cwd, next(filter(None, match.groups()))))
    folders = filter(None, (project, scratchpad))
    return os.path.isfile(file) and any(is_open_file(file, os.path.realpath(f)) for f in folders)


def is_project(folder, worktrees):
    """The home folder and those above it hold every file you have. Hidden folders hold settings and keys."""
    home = os.path.realpath(os.path.expanduser("~"))
    # The worktrees that Claude Code and Codex make for their sessions are in hidden folders too.
    return not holds(folder, home) and is_open_file(re.sub(rf"/\.({worktrees})/worktrees/", "/", folder), "/")


def holds(folder, path):
    """Whether path is this folder or lies in it. Names can't tell: on macOS /Users/anya and /users/anya are one folder."""
    parent = os.path.dirname(path)
    return os.path.samefile(folder, path) or parent != path and holds(folder, parent)


def is_open_file(file, folder):
    """Hidden files are settings and secrets; a path that leaves the folder starts with a dot too.

    On a disk with HFS+ some invisible characters don't count, so with one of them before the dot a name still means .env.
    """
    path = os.path.relpath(file, folder)
    return path.isprintable() and not any(part.startswith(".") for part in path.split(os.sep))


def main():
    if len(sys.argv) != 2 or not re.fullmatch(ADDRESS, sys.argv[1].rstrip("/")):
        sys.exit("allow-gate.py needs the address of your gate, for example: allow-gate.py https://gate.example.com")
    event = json.load(sys.stdin)
    if event.get("hook_event_name") == "PermissionRequest":
        # Codex starts the hook in the project folder. The one in the event is
        # the folder of the command, and the model chooses that.
        allowed = WAIT + WAKE, os.getcwd(), "claude|codex", None
        answer = {"hookEventName": "PermissionRequest", "decision": {"behavior": "allow"}}
    else:
        allowed = WAIT, os.environ.get("CLAUDE_PROJECT_DIR"), "claude", event.get("scratchpad_dir")
        answer = {"hookEventName": "PreToolUse", "permissionDecision": "allow", "permissionDecisionReason": "a command of gate"}
    if event["tool_name"] != "Bash":
        return
    asked = event["tool_input"]
    # With its network proxy, Codex asks about hosts too. The command is then
    # only one that is running, whoever wants to reach the host.
    about_a_host = (asked.get("description") or "").startswith("network-access ")
    if not about_a_host and is_ours(asked["command"], event["cwd"], sys.argv[1].rstrip("/"), *allowed):
        print(json.dumps({"hookSpecificOutput": answer}))


if __name__ == "__main__":
    main()
