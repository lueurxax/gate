#!/usr/bin/env python3
"""One Codex session from a script, for e2e.sh.

    codex-session.py SETTINGS HOOK PROMPT

`codex exec` ends together with the turn, and the wait for an answer ends with
it. So this talks to `codex app-server`, as the desktop app does, and stays
until the last wait has woken the chat and the chat has nothing left to do.

SETTINGS is the folder where the command from the app has connected gate, HOOK
the command line of allow-gate.py. The session works in the current folder, on
your account and with your AGENTS.md. Your other MCP servers, plugins and hooks
stay out of it, and so do the other folders that your sandbox may write to. Each
run has its own temporary CODEX_HOME, so the chat stays out of your list.
It shares your file-based sign-in without copying auth.json. It has a copy of your
config.toml, so files that this one names need absolute paths. After a crash of
the computer, delete ~/.codex/gate-e2e-* yourself.

Every finished item of the chat is printed as a line of JSON. Nobody is here to
answer, so a question to the owner is refused and printed with the type "asked".

CODEX names another program than `codex`, CODEX_MODEL another model than the one
in your settings.
"""
import json
import os
import queue
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
from pathlib import Path

# Tools of your account and of your computer, and what outlives a chat.
OFF = ("apps", "browser_use", "computer_use", "in_app_browser", "memories", "plugins", "remote_plugin", "skill_mcp_dependency_install")
WAKES = re.compile(r"/w/gtw_\S+ && codex queue ")


class Codex:
    """`codex app-server`: every message is a line of JSON."""

    def __init__(self, home, *options):
        # A Codex that has started this script has left its own variables here.
        env = {k: v for k, v in os.environ.items() if not k.startswith("CODEX")}
        self.home = home
        env["CODEX_HOME"] = home
        self.process = subprocess.Popen([os.environ.get("CODEX", "codex"), "app-server", *options], env=env, text=True,
                                        stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        self.arrived, self.calls = queue.Queue(), 0
        threading.Thread(target=self.listen, daemon=True).start()

    def listen(self):
        for line in self.process.stdout:
            self.arrived.put(json.loads(line))
        self.arrived.put(None)

    def next(self, what, seconds=None):
        try:
            message = self.arrived.get(timeout=seconds)
        except queue.Empty:
            sys.exit(f"codex: {what} has not come in {seconds} seconds")
        return message or sys.exit(f"codex has stopped, and {what} has not come")

    def send(self, **message):
        self.process.stdin.write(json.dumps(message) + "\n")
        self.process.stdin.flush()

    def call(self, method, seconds=60, **params):
        self.calls += 1
        self.send(id=self.calls, method=method, params=params)
        while True:
            message = self.next("the answer to " + method, seconds)
            if message.get("id") == self.calls and "method" not in message:
                return message["result"] if "result" in message else sys.exit(f"codex: {method}: {message['error']['message']}")

    def stop(self):
        self.process.terminate()
        self.process.wait()


def start(codex, settings, hook):
    """Starts a chat and returns its id. Without gate it doesn't start, and the model gets nothing."""
    info = codex.call("initialize", clientInfo={"name": "gate-e2e", "version": "1"})
    if not info.get("codexHome") or not os.path.samefile(info["codexHome"], codex.home):
        sys.exit("codex did not use the temporary home")
    codex.send(method="initialized")
    # The separate "codex queue" process reads the file, not app-server's -c.
    codex.call("config/value/write", filePath=os.path.join(codex.home, "config.toml"),
               keyPath="sqlite_home", value=codex.home, mergeStrategy="replace")
    gate = subprocess.run([os.environ.get("CODEX", "codex"), "mcp", "get", "gate", "--json"], env={**os.environ, "CODEX_HOME": settings},
                          stdout=subprocess.PIPE, check=True).stdout
    gate = {k: v for k, v in json.loads(gate)["transport"].items() if k in ("url", "http_headers")}
    servers = {name: {"enabled": False} for name in codex.call("config/read")["config"].get("mcp_servers") or {}}
    servers["gate"] = {**gate, "enabled": True, "required": True, "default_tools_approval_mode": "approve"}
    hooks = [h for place in codex.call("hooks/list", cwds=[os.getcwd()])["data"] for h in place["hooks"]]
    if not any(h.get("command") == hook for h in hooks):
        sys.exit("codex does not see the hook")
    return codex.call(
        "thread/start", cwd=os.getcwd(), model=os.environ.get("CODEX_MODEL"),
        sandbox="workspace-write", approvalPolicy="on-request", approvalsReviewer="user", config={
            "mcp_servers": servers,
            "hooks.state": {h["key"]: {"trusted_hash": h["currentHash"]} if h.get("command") == hook else {"enabled": False} for h in hooks},
            "projects": {os.getcwd(): {"trust_level": "trusted"}},  # otherwise Codex writes this into config.toml
            "sandbox_workspace_write.writable_roots": [],
            "shell_environment_policy.set.CODEX_HOME": codex.home,
            "notify": [],
        })["thread"]["id"]


def follow(codex):
    """Prints what happens until nothing can happen anymore."""
    busy, running, due = True, set(), 0  # a turn; commands that go on without it; waits that are over but have not woken the chat yet
    while busy or running or due > 0:
        message = codex.next("the message that wakes the chat", None if busy or running else 60)
        method, params = message.get("method"), message.get("params") or {}
        item = params.get("item") or {}
        if "error" in message:
            sys.exit("codex: " + message["error"]["message"])
        if method and "id" in message:
            show({"type": "asked", "method": method, **params})
            codex.send(id=message["id"], error={"code": -32000, "message": "The owner is not here."})
        elif method == "turn/started":
            busy = True
        elif method == "turn/completed":
            busy = False
            if params["turn"]["status"] != "completed":
                sys.exit(f"codex: the turn is {params['turn']['status']}: {params['turn'].get('error')}")
        elif method == "item/started" and item["type"] == "commandExecution":
            running.add(item["id"])
        elif method == "item/completed":
            show(item)
            running.discard(item["id"])
            if "failed to queue session message" in (item.get("aggregatedOutput") or ""):
                sys.exit("codex: a wait is over but can't wake the chat: " + item["aggregatedOutput"][-300:])
            if item["type"] == "commandExecution" and item["exitCode"] == 0 and WAKES.search(item["command"]):
                due += 1
            if item["type"] == "userMessage" and item["content"][0].get("text", "").startswith("gate:"):
                due -= 1


def show(item):
    print(json.dumps(item, ensure_ascii=False), flush=True)


def main():
    settings, hook, prompt = sys.argv[1:]
    for name in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
        signal.signal(name, lambda *_: sys.exit("stopped"))
    # "codex queue" needs a saved chat. Keep the temporary profile private
    # and outside the test folders that e2e.sh keeps after a failure.
    profile = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex").resolve()
    with tempfile.TemporaryDirectory(prefix="gate-e2e-", dir=profile if profile.is_dir() else None) as home:
        for name in ("auth.json", "auth.json.lock", "auth.lock", "AGENTS.md", "AGENTS.override.md"):
            if (profile / name).is_file():
                (Path(home) / name).symlink_to(profile / name)
        if (profile / "config.toml").is_file():
            shutil.copy(profile / "config.toml", home)
        run(home, settings, hook, prompt)


def run(home, settings, hook, prompt):
    options = [f"features.{name}=false" for name in OFF]
    options.append(f'hooks.PermissionRequest=[{{matcher="^Bash$",hooks=[{{type="command",command={json.dumps(hook)}}}]}}]')
    options.append(f"sqlite_home={json.dumps(home)}")
    codex = Codex(home, *(word for option in options for word in ("-c", option)))
    try:
        chat = start(codex, settings, hook)
        codex.send(id="turn", method="turn/start", params={"threadId": chat, "effort": "low", "input": [{"type": "text", "text": prompt}]})
        follow(codex)
    finally:
        for name in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
            signal.signal(name, signal.SIG_IGN)
        codex.stop()


if __name__ == "__main__":
    main()
