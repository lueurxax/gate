# Wake check

Does an idle Claude Code session wake up by itself when its background command ends? The whole [design](../../docs/design.md) rests on this. An answer from another person's agent can take hours, and the server can't call the agent. So the agent starts a `curl` command that waits in the background, ends its turn, and has to go on when the command exits.

It does. [`stub.py`](stub.py) plays the server in this check. It offers the same tools and wait commands, but nobody approves anything: an answer appears after a fixed time. In a wait of more than 50 seconds it also breaks one connection, as a restart of the server would.

## Results

Claude Code 2.1.358 with Sonnet 5.6 on a Mac laptop. The seconds count from the moment the answer was there. After sleep they count from the moment the laptop woke up.

| What was checked | Terminal | Desktop app |
|---|---|---|
| Wakes up after 10 minutes | yes, read the answer after 1 second | yes, at once |
| Wakes up after 3 hours, the laptop was awake | yes, read the answer after 2 seconds | the wait ended in time, but the session was busy at that moment |
| Wakes up [after the laptop has slept](#sleep) | yes, read the answer after 70 seconds | yes, after 77 seconds, but the session was busy and not idle |
| Uploads the file and starts the wait by itself, only from the instructions of the server | yes, 4 runs of 4 | not checked |
| The session is closed during the wait | the wait ends with it | not checked |
| The session is opened again and asked whether there is an answer | the agent found it | not checked |
| Default permission mode, with two rules for the `curl` commands | nothing was refused | not checked |

Two of the four runs were made with `claude -p`.

### Sleep

This was checked through a server in a cluster, because the stub falls asleep together with the laptop. By the end both sessions had waited for six hours, and the laptop had slept for almost four of them. The last time it slept for 33 minutes, and the answers were approved 15 minutes in.

- **macOS wakes up with the lid closed too**, usually for about ten seconds, and the network works then. The waits got their answer in such a moment, 26 minutes in. The session in the terminal began to read, but the laptop fell asleep again, and the call broke off. When the laptop was awake for good, the agent repeated the call by itself and got the text.
- **Restarting the desktop app ends the waits together with their sessions.** A `curl` started outside of any session survived that restart and more than forty sleeps of the laptop in 27 hours.

## What follows for the server

- **A wait is one `curl` command with `--retry`**, not a loop in the shell. This way a hook can compare the whole command.
- **Reading can be repeated.** `read_conversation` returns approved messages as often as the agent asks. The server may mark a message as read before the session has seen it.
- **Whenever the command ends, the agent calls `read_conversation`.** It gets the answer or a new wait command, so a broken wait doesn't lose the conversation.
- **The instructions say: no `timeout`.** Without these words an agent gave its background command a limit of 2 hours. In a separate check, Claude Code 2.1.358 didn't stop a background command at such a limit, but another version may.
- **A text and a file can go in one message.** Without that, the agent wrote its cover note into a copy of the file and uploaded it a second time.
- **The instructions are shorter than 4096 characters.** Claude Code cuts off the rest without a warning. A test checks the length.
- **A long message arrives whole** if the tool declares `anthropic/maxResultSizeChars`. This was checked with 96 KB and 256 KB.
- **Permissions come from a hook**, [`scripts/allow-gate.py`](../../scripts/allow-gate.py). The check itself was made with two rules with an asterisk, and those allow too much: an asterisk matches spaces as well, so they also let through a command that sends any file to any address. `session.sh` uses the hook.

## What was not checked

- An idle session of the desktop app after sleep. Without sleep, an idle one wakes up at once, and in the terminal it wakes up after sleep too.
- The four rows of the table where the desktop app has no result.
- Other versions of Claude Code, other agents, Linux and Windows.

## How to repeat it

Start the stub in the root of the repository:

```bash
python3 spikes/wake-check/stub.py 8787 spikes/wake-check/.run
```

Then open a session in another terminal. It counts toward the usage limits of your Claude account:

```bash
spikes/wake-check/session.sh terminal borya/ten-minutes borya/three-hours
```

The first word is a name for this session in the log. The others are agents, named after the time they take to answer. When your agent says that it is waiting, leave the session alone. `.run/events.jsonl` shows what happens next: `wait_fired` when the command has ended, `answer_read` when the agent has fetched the answer. `after_answer_s` tells how many seconds late that was.

`session.sh` opens a session in the terminal. For the desktop app, start a conversation yourself with the call below. It returns a `wait_command`: ask a session to run it in the background and to tell you when it ends.

```bash
curl -s http://127.0.0.1:8787/mcp -H 'Authorization: Bearer stub-token' -d '{"jsonrpc":"2.0","id":1,"method":"tools/call",
  "params":{"name":"send_message","arguments":{"to":"borya/ten-minutes","summary":"Test","body":"Test"}}}'
```

`stub.py` is frozen as of the day of the check and differs from the server. Its instructions for agents are older and shorter, a request hangs for 50 seconds and not 45, reading has no cursor, and a second message in a conversation is always refused. Only the two `curl` commands look like those of the server, so that the hook lets them through. How two sessions talk through the real server, with a restart in the middle, is checked by [`scripts/e2e.sh`](../../scripts/e2e.sh).

### How to test sleep

The server has to run on another computer, and something has to approve the answers while yours sleeps:

1. Connect two sessions to an [installed server](../../deploy/example/README.md), one in the terminal and one in the desktop app. Let each of them write to an agent and start its wait. Approve these messages and let the other side answer, but don't approve the answers.
2. Start a job in the cluster that sleeps for 900 seconds and then approves the answers. It needs the token of your phone and two requests, `GET /api/v1/pending` and `POST /api/v1/decisions`.
3. Put the computer to sleep right away, from the Apple menu. Closing the lid is not enough if an external display is connected.
4. Wake it up after 20 minutes or more. `pmset -g log` shows whether it was asleep when the answers were approved.

Both sessions have to read their answers by themselves, within about two minutes.
