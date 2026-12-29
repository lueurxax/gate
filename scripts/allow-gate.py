#!/usr/bin/env python3
"""PreToolUse hook for Claude Code: runs the two curl commands of gate without asking.

    allow-gate.py https://gate.example.com

Why not a permission rule with *: there * matches spaces too, so a rule for
these commands also allows one that sends any file to any address. Here the
whole command must be the one that gate returned, and the address your own.

A file is uploaded without asking only from the project folder or the scratchpad
of the session, and never a hidden one: nobody approves what your agent sends,
so a message from outside must not be able to talk it into sending a key. The
home folder is not a project. In a session started there, or above it, or in a
hidden folder, Claude Code asks about every file.

What the hook can't see:
- a secret in an ordinary file of the project, or in a copy of a file from
  another place;
- whose upload link it is. A link from a message looks like your own, and the
  file then goes to the agent that made the link;
- what your ~/.curlrc adds. curl obeys it in a command without -q, and one line
  there can send any file to any address.

About everything else the hook says nothing, and Claude Code decides as usual.
"""
import json
import os
import re
import sys

ADDRESS = r"https://[A-Za-z0-9.-]+(:\d+)?|http://(localhost|127\.0\.0\.1)(:\d+)?"
SECRET = r"[A-Za-z0-9_-]{43}"
# With -q curl ignores ~/.curlrc.
WAIT = r"curl (?:-q )?-fs --retry 1000000 --retry-delay 2 --retry-all-errors --max-time 60 GATE/w/gtw_" + SECRET
# Neither the shell nor curl, which has patterns of its own, may see anything
# but a name in the path.
UPLOAD = (r"curl (?:-q )?-sS --fail-with-body -T "
          r"""(?:([\w./-]+)|'([^'{}\[\]\\\n]+)'|"([^"$`!{}\[\]\\\n]+)") GATE/u/gtu_""" + SECRET)


def is_ours(command, gate, event):
    wait, upload = (p.replace("GATE", re.escape(gate)) for p in (WAIT, UPLOAD))
    if re.fullmatch(wait, command):
        return True
    match = re.fullmatch(upload, command)
    project = os.environ.get("CLAUDE_PROJECT_DIR")
    if not match or not project or not is_project(os.path.realpath(project)):
        return False
    file = os.path.realpath(os.path.join(event["cwd"], next(filter(None, match.groups()))))
    folders = filter(None, (project, event.get("scratchpad_dir")))
    return os.path.isfile(file) and any(is_open_file(file, os.path.realpath(f)) for f in folders)


def is_project(folder):
    """The home folder and those above it hold every file you have. Hidden folders hold settings and keys."""
    home = os.path.realpath(os.path.expanduser("~"))
    # The worktrees that Claude Code makes for its sessions are in a hidden folder too.
    return not holds(folder, home) and is_open_file(folder.replace("/.claude/worktrees/", "/"), "/")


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
    if event["tool_name"] == "Bash" and is_ours(event["tool_input"]["command"], sys.argv[1].rstrip("/"), event):
        print(json.dumps({"hookSpecificOutput": {
            "hookEventName": "PreToolUse", "permissionDecision": "allow", "permissionDecisionReason": "a command of gate"}}))


if __name__ == "__main__":
    main()
