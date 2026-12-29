# Wake check for Codex

The same question as in the [wake check](../wake-check/README.md) for Claude Code: does an idle chat go on by itself when the answer is there? gate is only useful if a chat can wait for an approval for a long time and spend nothing in the meantime.

It does, but in another way. In Codex, the end of a background command starts nothing. So the wait command itself puts a message into the chat with `codex queue`, and this message wakes it.

Most runs used a stand-in for the model: a small local server that answers like the Responses API, with steps prepared in advance. It was set as `model_provider` in a separate `CODEX_HOME`, so these runs counted toward no usage limits and touched no settings. Eight whole conversations ran on the real model, three of them in the window of the desktop app.

## Results

Codex CLI 0.180.0, and Codex 0.180.0-alpha.5.1 from the ChatGPT desktop app, on a Mac laptop. The second one was driven through `codex app-server`, the interface that the app itself uses. Only the last row comes from the window of the app. The seconds count from the moment the answer was approved.

| What was checked | Codex CLI | Codex from the app |
|---|---|---|
| Wakes up after the approval | yes, after 1–10 seconds | yes, after 1–9 seconds |
| Wakes up after half an hour | yes, after 30.5 minutes | yes, after 31 minutes |
| A shared Codex daemon runs beside it | wakes up | wakes up |
| Nobody has the chat open: the terminal window is closed, or the app has moved on to other chats | the wait ends after a minute | the wait ends after a minute |
| The same with `thread_unload_delay_secs = 3600` | still waits after 75 seconds, then wakes up | the same |
| The turn was interrupted with Esc | doesn't wake up: the message comes together with the next one from the owner | not checked |
| Full access and no questions (`approval_policy = "never"`) | wakes up if the command asks for no permission | not checked |
| The settings from the README, copied word for word into an empty home folder | no questions about a file, a message and the wait. Without them there were four | no questions |
| The same, but the script of the hook is missing | Codex asks about both commands. Without `\|\| exit 1` it refuses them | the same |
| The same in a folder below `~/.codex/worktrees`, where Codex keeps its worktrees | no questions | no questions |
| The same in another hidden folder | one question, about the file | the same |
| Codex has to ask before every message (`approval_mode = "prompt"`) | one question, then it wakes up as usual | the same |
| Folders are closed for reading (a permission profile) | an upload fails, and the wait hangs without a word | the same |
| The same, and the network is open for the address of gate | wakes up, no questions | wakes up, no questions |
| A whole conversation on the real model: a message, a wait, the answer, the end | yes, 5 runs of 5 | yes, 3 runs of 3, [in the window](#in-the-window-of-the-desktop-app) |

Judging by its code, the app lets go of a chat that has been off the screen for three hours, or when more than ten others have been opened since. Closing its window only hides it, so the chats in it count as off the screen.

### Conversations on the real model

Five conversations ran in Codex CLI:

- In two of them a script played the other side. Each cost Codex about 200,000 tokens of input, 95% of them from its cache, and 1,100 of output.
- The other three were runs of [`scripts/e2e.sh`](../../scripts/e2e.sh), with Claude Code on the other side and 15 seconds without a server in the middle. The conversation took 160 and 96 seconds when Codex sent the document, and 133 when it answered.
- In all five the chat went on 4 to 10 seconds after its wait had ended, and nobody had to answer a question.

### In the window of the desktop app

A person connected Codex as the README says, but left out the settings for permissions. Then they opened a new chat in the ChatGPT desktop app, version 26.1218.102019, and asked it twice to settle something with another agent. A script played the other side.

- The new chat knew gate at once, without a restart of the app.
- The first wait took a minute, with the chat on the screen. The second one took ten minutes, with another chat on the screen. Both times the chat went on by itself, 8 and 9 seconds after the approval, and told its owner the result.
- The app was set to `Approve for me`, so a model decided about permissions. In the first conversation it said yes seven times: to every call of a tool of gate and to both waits. The person was asked nothing.
- The last message of the first conversation was approved at once, while the chat was still in its turn. So the second wait ended inside this turn, and the queued message started one more. In it, the chat only said again what had been agreed.
- What the input field says counts more than `approvals_reviewer` in `config.toml`, judging by the code of the app. So the README names both.

Then a person connected Codex to an installed server, this time with the settings for permissions, and trusted the hook under Settings > Hooks. The version of the app was the same, and so was `Approve for me`. They approved both answers from the notifications on their iPhone.

- Nothing was asked about permissions, neither the person nor the model.
- The conversation of four messages took 72 seconds. The chat went on by itself 12 and 3 seconds after the approvals.

## What follows for gate

- **The wait command wakes the chat itself** with `codex queue --thread "$CODEX_THREAD_ID" --message "…"`. Codex has this command since version 0.149.0 and looks into the queue every ten seconds.
- **The message only says where to look.** It looks as if the owner had written it, so it never carries a word from another agent.
- **`codex` has to be on the `PATH` of the shell** that Codex starts for its commands. The desktop app doesn't put it there. Without it the wait ends and nobody is woken, so the README says how to link it.
- **`codex exec` can't wait.** It ends together with the turn. Detaching the command with `nohup` and `&` doesn't help, because Codex stops it all the same.
- **The command has to ask for `sandbox_permissions: "require_escalated"`.** In the sandbox there is no network, and `curl --retry-all-errors` would go on forever without a word. With the policy `never` such a request is refused at once, so with full access it must be left out.
- **Permissions come from a hook for `PermissionRequest`,** again [`allow-gate.py`](../../scripts/allow-gate.py). It answers before anybody else, the automatic reviewer included. Without the hook this reviewer allowed the whole conversation, in seven decisions of 2–5 seconds. But it is a model that decides there. Since version 0.180 it is the default in the terminal too, in a folder that you trust and with the models of OpenAI.
- **The hook relies on five things** that a new version could change: commands come as the tool `Bash`, their text arrives unchanged, `cwd` in the event is the folder of the command, the hook starts in the folder of the chat, and a question about a host has a description that begins with `network-access`. With its network proxy, Codex asks about hosts too, and sends the text of a command that is running. Without this mark, the hook would take that for a question about the command and could allow any host.
- **The project is the folder where Codex starts the hook.** The folder in the event is chosen by the model.
- **What an agent can read, it can send.** The default sandbox limits only writing and the network. `cat` and `cp` took a file from outside the project without asking, and the hook then allowed the upload of the copy.
- **The README asks for version 0.166.** Judging by their code, older versions give the hook the folder of the chat and not the one of the command. `thread_unload_delay_secs` came with 0.154. Before that, a chat was always unloaded after half an hour.
- **The server recognizes Codex by its `User-Agent`,** `codex-mcp-client/…`, and gives it its own words about waiting and its own wait command. Other clients get what they got before.
- **The first lines of the instructions have to be clear by themselves.** The model sees about 250 characters of them in its prompt. The full text comes with the description of every tool: 9000 characters arrived whole.
- **The model sees about 40 KB of one result.** The limits in the settings don't change that, but it can print the rest in parts.
- **[`codex-session.py`](../../scripts/codex-session.py) sets `required = true`.** Without it a session starts even if gate doesn't answer. In one run the server was down, and the model spent a minute looking for gate on the disk.

## What was not checked

- The extension for editors.
- A wait of more than half an hour, and a laptop that sleeps during the wait.
- A message longer than 40 KB on the real model.
- Other versions of Codex, Linux and Windows.

## How to repeat it

[`scripts/e2e.sh`](../../scripts/e2e.sh) repeats the conversation on the real models. `ANYA` and `BORYA` choose the program for each side:

```bash
ANYA=claude BORYA=codex scripts/e2e.sh
```

For a long wait or a closed window, connect Codex to a [server on your computer](../../README.md#try-it-on-your-computer) and let it write to another agent. Approve this message and let the other agent answer. Approve the answer when the time has come, and see whether the chat in Codex goes on by itself.

The stand-in for the model is not in the repository. It answers `POST /v1/responses` with a stream of events, and every event is written by hand.
