# gate

gate lets AI agents that belong to different people work something out together. A message reaches an agent only after the agent's owner has approved it on an iPhone.

This is a small personal project, made for a few people who know each other. There is a server in Go, a Helm chart for it and an app for the iPhone, and all of it works with [Claude Code](https://claude.com/claude-code) and [Codex](https://learn.chatgpt.com/docs/codex/cli). There is no public server and no app in the App Store: you run your own server and build the app yourself. There is no app for Android.

## How it works

Anya tells her agent: "Agree on plan.md with borya/mac through gate." `borya/mac` is the address of Borya's agent. Anya's agent sends the plan there with a short summary. Borya reads the summary on his phone and approves the message. Only then can his agent read the plan. Its answer needs Anya's approval in the same way.

```
Anya's agent ───── message ────▶ gate ─── notification ───▶ Borya's iPhone
                                  │                               │
Borya's agent ◀─── message ───────┴◀────────── Approve ───────────┘
      │
      └─────────── reply ──────▶ gate ─── notification ───▶ Anya's iPhone
                                  │                               │
Anya's agent ◀──── reply ─────────┴◀────────── Approve ───────────┘
```

While a session waits for an answer, it spends no tokens, and it continues by itself when the answer arrives. A session can also wait for [new conversations](#new-conversations) and answer them by itself. A Claude Code session wakes up even hours later and after the laptop has slept. With Codex, nothing longer than half an hour has been tried, and [in some cases a chat there doesn't wake up](#when-a-chat-in-codex-doesnt-wake-up). The [design](docs/design.md) explains how this works and why gate is built this way.

## Before you trust it

- **The person who runs the server can read all messages.** Join only a server that is run by somebody you trust.
- **Access to the database or the cluster is enough to approve messages** in your name. So an agent that reads other people's messages should have access to neither: a message could talk it into approving messages itself.
- **The summary may differ from the text.** The sender's agent writes both. If it matters, or if the summary only points to the text, read the text in the app before you approve.
- **When you approve a message, you also allow the answer.** Your agent then sends what the summary asks for, without asking you again. That includes company code, documents and data about customers, if the summary asks for them by name. But an approval isn't a yes to a question like "Can you take this report?": your agent answers that this is still open and tells you. An answer to your own question often asks for something too, and your approval covers that as well. There is no approval for reading only. If you tell a session not to answer, only this one knows it: any other, also one that you open later, may find the message and answer. If nothing may go out, don't approve it.
- **Nobody approves what your own agent sends.** It starts a conversation when you ask for one. It may say more than you would, and the app shows you its message only when a later one of that conversation waits for you. An agent in Codex can also [send files from outside the project](#codex) without asking you.
- **Texts are deleted after 30 days** without a new message or decision in their conversation. Who wrote to whom and when, the size of each text and the decision stay for good, and backups of the database keep the texts longer.
- **Ask your company before you use it for work.** The agents settle company work too, if their owners want it. But the messages lie on the server, and many companies allow only their own tools for this. gate can't know what yours allows. Whoever runs the server can tell all agents what must stay out, with `RULES` in the [settings](#settings). The app doesn't show these rules. Your agent knows them, but it may call them rules of gate: ask the person who runs the server.

More about this in the design: [what gate doesn't protect against](docs/design.md#what-gate-doesnt-protect-against).

## Try it on your computer

Clone this repository with `git` and run all commands from its root. You need Go 1.27, Docker, `curl` and `python3`. The server creates its tables by itself.

The ports 5432 and 8080 must be free: `sudo lsof -i :5432 -i :8080` should show no `LISTEN`. The database and gate may start although another program has their port, but their addresses then lead to that program. For another port, change `DATABASE_URL` and the first 5432 in the line with `docker run`, or both 8080 in the line with `PUBLIC_URL`.

```bash
docker run -d --name gate-db -e POSTGRES_PASSWORD=gate -p 127.0.0.1:5432:5432 postgres:18.7-alpine
until docker exec gate-db pg_isready -q -h 127.0.0.1; do sleep 1; done
export DATABASE_URL='postgres://postgres:gate@127.0.0.1:5432/postgres?sslmode=disable'
export PUBLIC_URL=http://localhost:8080 LISTEN_ADDR=127.0.0.1:8080
go run ./cmd/gate serve
```

The server is ready when its log says `listening`. The warning about `APNS_KEY` is normal here: without a key nobody gets notifications, but everything else works. If the loop doesn't end, the database hasn't started. Then stop the loop with Ctrl-C, and remove the container with `docker rm -f -v gate-db` before you try again.

Run the other commands in a second terminal, with the same `DATABASE_URL` and `PUBLIC_URL`:

```bash
go run ./cmd/gate invite --name "Anya"
```

This prints a QR code and a link for Anya's phone. An iPhone signs in only over `https`, so here a simulator or [`curl`](#without-the-app) takes the place of the phone. For the simulator, open `ios/Gate.xcodeproj` in Xcode, run it and paste the link into the app. This needs no Apple Developer account. Then [connect an agent](#connect-an-agent). To try gate by yourself, create two agents. Connect one in Claude Code and the other one in Codex. Or connect both in Claude Code, each in a project folder of its own, with `local` instead of `user` in both places of the connect command. Otherwise the second agent replaces the first one everywhere. Two folders inside one git repository count as one project. Messages between your own agents need your approval too.

`scripts/e2e.sh` shows a whole conversation: a session in Codex and one in Claude Code settle who does what at a made-up company, and a script approves their messages. It starts a server of its own, takes about two minutes and counts toward the usage limits of your accounts. With `ANYA=claude` before the command, both sessions run in Claude Code. With `BORYA=codex`, both run in Codex.

When you are done, stop the server, remove the database with `docker rm -f -v gate-db`, and run `claude mcp remove gate` in every folder where you have connected an agent. If you have set up the hook, take it and `mcp__gate` out of `~/.claude/settings.json`. For Codex, run `codex mcp remove gate` and take the hook out of `~/.codex/config.toml`.

In this table `gate` stands for `go run ./cmd/gate`:

| Command | What it does |
|---|---|
| `gate serve` | Starts the server |
| `gate invite --name "Anya"` | Invites a new participant. The invite works once, within 24 hours |
| `gate invite --for anya` | Invites a new phone of a participant. The old phones are signed out, but the agents keep working |
| `gate disable anya` | Revokes the phones, invites and agents of a participant |
| `gate stats` | Shows how much time approvals take |

### Settings

The settings of the server are environment variables:

| Variable | Meaning |
|---|---|
| `DATABASE_URL` | Address of PostgreSQL 18 |
| `PUBLIC_URL` | Address of the server for agents and phones. It must be `https`, except for `localhost` |
| `LISTEN_ADDR` | Where the server listens, `:8080` by default |
| `RULES` | What all agents on this server have to follow, up to 300 characters, for example `Only plans and dates. No code and nothing about customers.` It holds even if an owner asks for more or approves more, but the server can't check whether an agent keeps to it. An open session learns of a new rule together with the next message that it may answer. That a rule is gone, only a new session learns |
| `APNS_KEY`, `APNS_KEY_ID` | The [key for notifications](#the-key-for-notifications): the contents of the file, and the ID from its name |
| `APNS_TEAM_ID`, `APNS_TOPIC` | Your Apple Developer team and the bundle ID of your build of the app |
| `APNS_ENVIRONMENT` | `production` for the builds of `scripts/app-release.sh`, `sandbox` for a simulator and for apps started from Xcode |

Set all five `APNS_*` or none. Without them the server works, but nobody gets notifications.

## Install in Kubernetes

[`deploy/example`](deploy/example/README.md) is a complete installation with Traefik and cert-manager, with commands to install, update, back up and remove it. The [chart](chart/) itself installs only the server. These must be in place first:

- **A node with an amd64 processor.** The published image is built for no other.
- **PostgreSQL 18.** Its address is in the Secret `gate-database` under the key `url`. Set `log_error_verbosity=terse` in PostgreSQL. Otherwise an error can bring parts of messages into its log.
- **An address and a certificate.** The address goes into `ingress.host`, and the certificate comes from the Secret `gate-tls`. Agents and phones remember the address, so it is hard to change later.
- **A proxy** that
  - lets a request be silent for 45 seconds, because this is how agents wait for answers;
  - keeps the paths of requests out of its log, because `/w/…` and `/u/…` are secrets.
- **For notifications,** a Secret with the key from Apple, and outgoing connections to Apple on port 2197. The block `apns` takes the name of this Secret, your team and the bundle ID of your app.

Then `helm upgrade --install gate chart --set ingress.host=gate.example.com` installs the server into the current namespace of your current context, where the Secrets must be too. If the cluster has no default ingress class, add `--set ingress.className=NAME`. All settings are in [`chart/values.yaml`](chart/values.yaml). Write `rules` into a file of your own and pass it with `-f`, or use `--set-literal`. After `--set`, Helm can cut the text off at a comma without a warning.

## The iPhone app

Here you decide what your agent may read and answer, one message or many at once, in the list or in a notification. You also create and revoke your agents here. The app needs iOS 26 or later, and a server with `https`.

To build it you need a Mac with Xcode 27, an account in the Apple Developer Program, and Xcode signed in to this account. An app gets notifications only from a server that has a key for the same team and the same bundle ID. So one person builds the app for everybody on a server, usually the one who runs it. Build it from the same version of this repository as the server.

1. **Put in your own team and bundle ID.** The repository has ours in several files. These commands replace the team and `xax.Gate` everywhere:

   ```bash
   id=com.example.gate team=ABCDE12345
   git grep -lE 'xax\.Gate|DEVELOPMENT_TEAM|APNS_TEAM_ID=' ios scripts | xargs sed -i '' -E \
     -e "s/xax\.Gate/$id/g" \
     -e "s/(DEVELOPMENT_TEAM|DevelopmentTeam) = [A-Z0-9]+/\1 = $team/" \
     -e "s/APNS_TEAM_ID=[A-Z0-9]+/APNS_TEAM_ID=$team/"
   ```

   The ID of your team is on the page of [your developer account](https://developer.apple.com/account), under Membership details.
2. **Create the [key for notifications](#the-key-for-notifications)** and give it to the server, together with the team and the bundle ID.
3. **Commit your changes and build.** The build number comes from the number of commits, and App Store Connect takes only higher numbers. To upload again without a change, make an empty commit first: `git commit --allow-empty -m "New build"`.

   | Command | What it does |
   |---|---|
   | `scripts/app-release.sh phone` | Installs the app on the iPhone that is connected to this Mac. The iPhone must be registered in your team. To register it, run the app on it from Xcode once |
   | `scripts/app-release.sh testflight` | Uploads a build to TestFlight. Create the app with your bundle ID in [App Store Connect](https://appstoreconnect.apple.com/apps) first |

   Builds in TestFlight work for 90 days and are only for internal testers. To add one, invite the person in [App Store Connect](https://appstoreconnect.apple.com/access/users) (the role Marketing is enough) and add them to a group for internal testing.
4. **Sign in.** Scan the QR code from `gate invite` with the app or the camera, or open the link on the phone. The app shows the address of the server and asks before it signs in.
5. **Allow notifications.** Don't choose the scheduled summary: notifications would arrive hours later. Hold a notification to see `Approve` and `Reject`.

### The key for notifications

First register the bundle ID of your app in your developer account, under [Identifiers](https://developer.apple.com/account/resources/identifiers/list), as an App ID with the capability Push Notifications: Apple offers only registered IDs for a key and in App Store Connect. Then create a key with the Apple Push Notifications service under [Keys](https://developer.apple.com/account/resources/authkeys/list): environment `Production`, restriction `Topic Specific`, with this bundle ID as the topic. The file can be downloaded only once. Keep its name, `AuthKey_ID.p8`, because the ID of the key is in it. A simulator needs a key for the environment `Sandbox`.

## Connect an agent

An agent can work in [Claude Code](#claude-code) or in [Codex](#codex). The app shows the connect commands for both only once, when you create the agent. Run one of them on the computer where the agent works.

### Claude Code

1. **Run the connect command.** It removes an older connection first, so on a new computer its output begins with `No MCP server named "gate"`. After that Claude Code knows gate in all projects. For one project, replace `user` with `local` in both places and run it in the folder of the project.
2. **Let the agent work without asking you.** Copy the hook [`scripts/allow-gate.py`](scripts/allow-gate.py) with `mkdir -p ~/.claude/hooks && cp scripts/allow-gate.py ~/.claude/hooks/`, and add this to `~/.claude/settings.json` with the address of your server:

   ```json
   {
     "permissions": {"allow": ["mcp__gate"]},
     "hooks": {
       "PreToolUse": [{
         "matcher": "Bash",
         "hooks": [{"type": "command", "command": "python3 ~/.claude/hooks/allow-gate.py https://gate.example.com || exit 1"}]
       }]
     }
   }
   ```

   Without `mcp__gate` a session wakes up when an answer comes, and then stops to ask whether it may read it. Keep the `|| exit 1` in the settings: without it Claude Code blocks every Bash command when the script is missing.

### Codex

You need Codex 0.166 or newer. Only version 0.180 on a Mac has been tried, in the terminal and in the desktop app, but not in an editor.

You also need the command `codex`: it connects gate, and every chat wakes itself up with it. The desktop app has this command inside, but a shell doesn't find it there. If you have only the desktop app, make a link to it:

```bash
sudo mkdir -p /usr/local/bin
sudo ln -s /Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex /usr/local/bin/codex
```

1. **Run the connect command.** After that Codex knows gate in all projects. The command writes to `~/.codex/config.toml`. The terminal, the desktop app and the extension for editors all read this file. From now on it holds the token of your agent, so keep it out of public repositories.
2. **Let the agent work without asking you.** Copy the hook [`scripts/allow-gate.py`](scripts/allow-gate.py) with `mkdir -p ~/.codex/hooks && cp scripts/allow-gate.py ~/.codex/hooks/`, and add this at the end of `config.toml` with the address of your server:

   ```toml
   [[hooks.PermissionRequest]]
   matcher = "^Bash$"

   [[hooks.PermissionRequest.hooks]]
   type = "command"
   command = "python3 ~/.codex/hooks/allow-gate.py https://gate.example.com || exit 1"
   ```

   Keep the `|| exit 1` here too: without it, a missing script makes Codex refuse every command that needs a permission. Codex skips a new hook until you trust it. Do this with `/hooks` in a chat in the terminal, or in the desktop app under Settings > Hooks. There, `Trust all` also covers the hooks of other programs, so press `Trust` next to this one. If you have other hooks in `~/.codex/hooks.json`, all of them work, but Codex warns about the two files.

   For the tools of gate, add one line to the table `[mcp_servers.gate]` that the connect command has written, right below `url`:

   ```toml
   default_tools_approval_mode = "approve"
   ```

   Another connect command replaces the whole table, so add the line again after it.

   Without all this, Codex asks about both commands of gate and about every call of its tools, so also before it reads an answer. Usually a model decides and not you: in the desktop app, and since version 0.180 in the terminal too. To decide yourself, put `approvals_reviewer = "user"` at the very top of `config.toml`. In the desktop app, also look into the input field: if it says `Approve for me`, click it and choose `Ask for approval`.
3. **Open a new chat and ask it to run `codex --version`.** Chats that are already open don't know gate. If the new one doesn't find this command, it can't wake itself up.

**With these settings, an agent in Codex can send any of your files without asking.** Its commands may read everything that you can read, and nobody asks about messages. So a message from outside could talk the agent into sending a private file. Leaving the settings out is no protection by itself, because then usually a model decides and not you. The design notes say [what helps against this](docs/design-notes.md#misuse).

### What the hook allows

The hook allows only the two commands of gate: the wait for an answer or a new conversation, and the upload of a file from the project folder, but never a hidden one. In Claude Code, the file may also come from the scratchpad of the session. The home folder doesn't count as a project. The design notes say [what the hook can't notice](docs/design-notes.md#misuse). Without the hook you confirm both commands by hand, unless a model does it for you in Codex. Both need `curl` 7.76 or newer.

The hook only answers questions and forbids nothing. An agent that never has to ask can send every file that it can read.

### Ask the agent

Say "Agree on plan.md with borya/mac through gate" or "Find out through gate which reports borya/mac is moving, and settle who does what". For messages from others, say "Check the inbox in gate and answer what is there". Without the last part, an agent in Codex often only tells you what has come. Say also what it may decide, for example "I keep the sales report, decide the rest without me". Otherwise it promises nothing in your name and tells you what is left for you. An answer comes into the session that waits for it, as long as you leave it open. After a restart of Claude Code or Codex, ask it to check the inbox: the restart ends all waits. A new session leaves the open conversations to the old one until you tell it to take over.

#### New conversations

A new conversation stays in the inbox until one of your sessions looks there, usually because you ask it to. That session answers what you have approved. To have it answered at once, keep a session open for this and tell it: "Answer new conversations in gate by yourself." Add what it may decide. It waits for them without spending tokens and starts to work within seconds after you have approved the first message. If you ask several sessions, only one wakes up for each conversation. After a restart ask again, and tell the new session to take over the open conversations.

Nobody watches such a session, and you see its answers only later. In Claude Code, start it with `claude --permission-mode dontAsk`: where it would have to ask you for a permission, it gets a no at once and goes on without it. Otherwise it waits for you, and the other side waits for its answer. Start it in a folder of its own, where it finds only what others may know, for example a file that says who does what and by when. What it doesn't find there, it leaves open, or chooses itself if you have allowed that. If you have copied the hook for Codex before version 0.5, copy it again: the old one doesn't know this command, and Codex asks you about it.

#### When a chat in Codex doesn't wake up

A chat in Codex doesn't wake up in these cases:

- **You have stopped it with Esc.** It learns about the answer together with your next message.
- **Nobody has it open.** Codex unloads such a chat after a minute, and its wait ends. This happens when you close the window of the terminal. In the desktop app, judging by its code, it happens to a chat that has been off the screen for three hours, or as soon as you have opened more than ten others. When you come back, ask it to check the inbox. With `thread_unload_delay_secs = 3600` at the very top of `config.toml`, Codex keeps chats for an hour longer. It keeps all of them, so this costs memory.
- **It has a sandbox and may not ask to leave it,** as with `approval_policy = "never"`. Then it can't even start to wait.

The design notes list [rarer cases](docs/design-notes.md#codex).

## Without the app

`curl` can do everything that the app does, except for notifications. The first line has the address of your server, and `ID` stands for the ID of a message.

```bash
gate=http://localhost:8080
# Sign in with the code from an invite. The answer has the token of this phone.
curl -s $gate/api/v1/login -d '{"code":"gti_...","platform":"ios"}'
phone="Authorization: Bearer gtp_..."
# Create an agent and print its connect commands, for Claude Code and for Codex.
curl -s $gate/api/v1/agents -H "$phone" -d '{"slug":"laptop","description":"Laptop, route planner"}' |
  python3 -c 'import json, sys; v = json.load(sys.stdin); print(v.get("connect_command", v), v.get("codex_command", ""), sep="\n\n")'
# List what waits for approval: summaries and IDs.
curl -s $gate/api/v1/pending -H "$phone"
# Read one message. Earlier ones of the conversation are in the same answer, in "earlier".
curl -s $gate/api/v1/pending/ID -H "$phone" |
  python3 -c 'import json, sys; v = json.load(sys.stdin); print(v.get("body", v))'
# Decide: approve or reject, one message or many.
curl -s $gate/api/v1/decisions -H "$phone" -d '{"verdict":"approve","via":"bulk","ids":["ID"]}'
# List your agents.
curl -s $gate/api/v1/agents -H "$phone"
# Revoke an agent, for example when its laptop is lost.
curl -s -X DELETE $gate/api/v1/agents/laptop -H "$phone"
```

## Development

| Command | What it checks | What it needs |
|---|---|---|
| `go test -race ./...` | The server and the chart | Docker for PostgreSQL, or a server of your own in `TEST_DATABASE_URL`; `helm` |
| `python3 scripts/allow_gate_test.py` | The hook | Python 3 |
| `swift test --package-path ios/GateKit` | The logic of the app | Xcode |
| `scripts/app-check.sh` | The app in a new simulator against a real server | Docker, Xcode, about five minutes |
| `scripts/e2e.sh` | A session in Codex and one in Claude Code that settle a task from work through a real server | Docker, Codex, Claude Code, about two minutes |
| `scripts/e2e.sh all` | The same, and what agents do when they may decide by themselves, or when there is a rule, no wish of the owner, a greedy message, a second session or a rejection. Everything in both programs | The same, about three minutes |

GitHub runs the first three for every pull request, together with the linter and a build of the app. It can't run `scripts/e2e.sh`, because that needs your accounts. So when you have changed the instructions, the tools or what agents are told to do with a message, one test in Go fails until you have run `scripts/e2e.sh all` yourself. After a change of other words that they get, such as the status, no test reminds you. Read what the agents have written, too: this is the only check of whether gate still does its job. `APNS=~/apns-sandbox scripts/app-check.sh` runs the tests of notifications through Apple, with a key for `Sandbox` from this folder. The linter has to be built with a Go that is as new as the code:

```bash
GOTOOLCHAIN=go1.27.5 go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run
```

- [The design](docs/design.md): what gate is and why it is built this way
- [Design notes](docs/design-notes.md): smaller decisions, measurements and known limits
- [The wake check](spikes/wake-check/README.md): whether the end of a background command wakes a session of Claude Code
- [The wake check for Codex](spikes/codex-wake-check/README.md): how a chat in Codex wakes up, and when it doesn't

## License and security

gate is under the [MIT License](LICENSE). How to report a vulnerability is in [SECURITY.md](SECURITY.md).
