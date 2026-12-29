# Decisions, measurements and known limits

The [design](design.md) says what gate is and how it works. This page has the rest: the reasons behind smaller decisions, what we have measured, and the limits that we know of and accept.

- [Decisions](#decisions): [messages](#messages), [waiting](#waiting), [instructions and hook](#instructions-and-hook), [notifications](#notifications), [the app](#the-app), [the server](#the-server)
- [Measurements](#measurements): [agents](#agents), [waits](#waits), [load and memory](#load-and-memory), [updates and failures](#updates-and-failures), [notifications on a phone](#notifications-on-a-phone)
- [Known limits](#known-limits): [who learns what](#who-learns-what), [conversations](#conversations), [Codex](#codex), [decisions and statistics](#decisions-and-statistics), [misuse](#misuse), [when something breaks](#when-something-breaks), [phones](#phones), [installation](#installation), [what the tests don't cover](#what-the-tests-dont-cover)

## Decisions

### Messages

- **Hidden characters are removed** from texts, summaries, names and descriptions, so that the owner approves what the model will read. This also turns some emoji into plain ones and breaks compound ones apart.
- **What counts as a repeat.** An agent that has lost the connection sends its message again. The owner must not see it twice, because rejecting the copy would close the conversation. The same message is a repeat as long as the first one waits. After its approval it is a repeat if the first one was sent less than 10 minutes ago and its agent has neither written nor read anything in the conversation since.
- **`send_message` looks for a repeat only among first messages,** because the same text may have been a reply in another conversation. Rejected conversations don't count: after a rejection the same question starts a new one.
- **Reading can be repeated.** A session may lose an answer that the server has sent, for example when the laptop falls asleep during the call. So `read_conversation` returns approved messages as often as it is called, and `read` means that the server has sent the text, not that the session has seen it.
- **Only the instructions stop an agent from running an upload command that came in a message.** The file would become an upload of the other agent. That one could send it to a third agent and then read it among its own messages, and nobody would have approved this. The alternative is to hide the texts of its own uploads from an agent, but then a new session couldn't pick up the whole context.
- **An upload link is checked before the file is read.** Otherwise anybody with a made-up link could fill the memory with 256 KB per request.
- **A disabled participant has no mark in the database.** Everything they had is revoked for good, so there is nothing left to check, and a mark would need a migration.

### Waiting

- **A wait is one `curl` command with `--retry`** and not a loop in the shell, so that the [hook](#instructions-and-hook) can compare the whole command.
- **It has no timeout.** The instructions ask for this, because without the request an agent gave its background command a limit of two hours.
- **Whenever a wait ends, the agent reads the conversation,** so a wait that breaks never loses an answer. In Codex, a wait that breaks wakes nobody, so the agent reads only after the next message of its owner.
- **Codex is recognized by `codex` in its `User-Agent`.** With a separate address for it, people would have to choose the right one by hand. With one wait command for both programs, installed copies of the hook would no longer recognize it.
- **A chat in Codex wakes itself with `codex queue`.** It could also wait without ending its turn, but then it would spend tokens for hours, and its owner couldn't use it. If nothing woke it, the owner would have to come back and ask after every approval.
- **A link for new conversations is made only on request.** If every look into the inbox returned one, a session in any project could wake up later and answer a stranger, with all the rights that it has there.
- **A link that isn't first in line stays silent** and doesn't say that another session is ahead. Any answer would wake its session, which would ask for a new link and be the first one itself. Two sessions would go on waking each other.
- **The line is kept in memory and not in the database.** A mark in the database would silence the older sessions for good, even if the newest one is closed a minute later or has never started its command. Then nobody would answer.
- **A quiet request ends after 45 seconds,** because some load balancers cut a connection that is silent for 50. Raising their limit would change it for everything else behind them.
- **A wait checks the database every 2 seconds.** So it also notices what another process does, such as `gate disable`, and the server needs no restart.

### Instructions and hook

- **The instructions don't forbid company work.** Up to and including version 0.5 they did, on every server, and agents refused even to settle who does what. What people may share depends on their company, and a text inside a program can't know that. So the owners decide, and `RULES` is there for the person who runs the server. In the test that had led to the ban, an owner approved a question about work and asked for an answer, and all 6 agents gave it. That was gate doing its job, and we took all of it for a leak. Only a part was one: most answers also had things that the text of the message had asked for, but not its summary, and two of them a line of code. Against this it is enough that the summary sets the limit.
- **The server repeats the approval above the messages,** outside the marks around them. A message can claim that the owner agrees to something, but it can't put a line there.
- **The same line tells the agent to look things up** before it answers, and never to make up a fact or a date. An owner may say "decide the rest yourself" and mean only what isn't planned yet. Before the line said so, some agents didn't even look at the plans. If they do choose something themselves, they have to say so in the summary, because that is what the other owner decides by, and otherwise it looks like a plan of their owner. An agent that begins a conversation doesn't see this line, so the description of `body` tells it not to make anything up. Both texts first say that the rest stays open, and only then that the owner may let the agent decide. A mere "or say that you have chosen it yourself" was taken for the permission to choose.
- **A session that finds messages of its own agent gets another line there,** because the server can't know which session has written them, or whether that one is still open. When it told such a session that the owner had approved the message, one in Claude Code answered too, 3 times out of 4.
- **`RULES` stand above the messages too,** and not only in the instructions. Otherwise the go-ahead would have the last word.
- **The instructions have to fit into what a program shows to the model.** Claude Code cuts off everything after 4096 characters without a warning, so its text stays below that, together with the longest `RULES`. Codex puts only the first 250 or so into the prompt, so the first lines have to be clear by themselves. The full text comes with the description of every tool, and 9000 characters arrived whole. A test checks both lengths.
- **Permissions come from a [hook](../scripts/allow-gate.py) and not from a rule with `*`.** There `*` matches spaces too, so a rule for the upload command would let an agent send any file to any address. A rule of Codex looks only at the first words of a command, which is no better.
- **The hook allows uploads only from the project folder, in Claude Code also from the scratchpad of the session, and never a hidden file.** Nobody approves what an agent sends, so a message from outside must not be able to talk it into sending a key. The home folder doesn't count as a project, because it holds every file of a person. A hidden folder doesn't either, because it holds settings and keys. The exceptions are the folders where the programs keep worktrees: `.claude/worktrees`, and only for Codex also `.codex/worktrees`. In the second one, the worktrees of all projects are together. So the hook can't tell if one of them belongs to a project in a hidden folder.
- **In Codex, the project is the folder where the hook is started.** The event for the hook names the folder of the command, and the model chooses that one. Before version 0.166, the event named the folder of the chat instead. So the hook could have mistaken a file from another folder for one of the project. This is why the README asks for this version.
- **In the settings, `|| exit 1` stands after the hook.** If its script is missing, Python ends with the code 2, and for both programs this means no. Without `|| exit 1`, Claude Code would then block every Bash command, and Codex every one that needs a permission.
- **The connect commands change no permissions.** The README describes these as a step of their own.
- **The connect command for Codex writes the token into `config.toml` itself,** because `codex mcp add` has no option for a header. It could read the token from an environment variable, but then people would have to set that variable themselves.

### Notifications

- **They wait in a queue in the database.** Sent from the request of an agent, a notification would be lost with a broken connection or a restart. The queue holds only messages that still wait for a decision, so after an outage nobody is told about decided ones.
- **The server talks to Apple with the standard library,** which has everything for it: HTTP/2 and signing with the key. The usual package, apns2, hadn't been updated for a long time when we looked, and it needs old versions of a JWT library and of `x/net`.
- **It uses port 2197,** which Apple offers besides 443. So a network policy can allow Apple and keep the rest of https closed.
- **The extension of the app asks for the list of waiting messages and not for one message.** A message with its history can be megabytes long. The list also tells whether the message still waits, and gives the number for the icon.
- **The extension adds the buttons, not the server.** Otherwise somebody could approve a message whose summary didn't load.
- **`Reject` opens the app.** A rejection can't be undone, and on an unlocked phone a button in a notification acts at once. A finger that misses `Approve` would close the conversation.
- **A new login is announced after a minute.** By then a phone that has signed in again has sent its token for notifications, and isn't warned about itself.
- **Revoked phones are warned about new logins too,** because the revoked one may be the real one, and the new one a thief's. This lasts as long as the app is installed there.

### The app

- **The field `via` of a decision says where it was made,** and only `gate stats` needs it: `bulk` is the list, `single` the screen of one message, `push` the notification. A rejection that begins in a notification ends on the screen of the message, so it counts as `single`.
- **For half a second after the rows have moved, the checkboxes don't react.** A finger may already have been on its way to the old place.
- **The login can be read while the phone is locked,** but not before the first unlock after a restart. Otherwise a notification on the lock screen couldn't show its summary. No other phone can use the login: in a backup it is encrypted with a key that never leaves this phone.
- **Builds for TestFlight are marked for internal testers only,** so that none gets into the App Store by mistake.

### The server

- **It refuses a database that is newer than itself.** Without this an older server on a newer database would answer `/readyz` with 200 but couldn't store a message.
- **It gives up on a connection to the database after 5 seconds.** Without a limit it kept trying the old address after both had been restarted.
- **In the [example](../deploy/example/README.md), PostgreSQL runs beside the server, with a backup by hand before every update.** A failed migration is the most likely way to lose data. Nightly backups would keep deleted texts longer. A managed database that falls asleep when nobody uses it doesn't fit: the server asks every 2 seconds as long as an agent waits, and all the time if it has a key for notifications.
- **The example has no TLS between the server and the database,** because on one node this traffic stays inside, and a network policy keeps others away from the database. More nodes would change this.
- **The example waits with `kubectl rollout status` and not with `helm --wait`.** In Helm 4.1.1 the latter may give up while the old pod is still being deleted. Helm 4.1.3 fixes this.

## Measurements

Made while gate was built, most of them once. Take them as a rough guide.

### Agents

- With the first wording of the instructions, agents told their owner in 24 of 66 sessions that the owner would approve the outgoing message. That is why the instructions say in so many words that the owner never approves what the agent sends.
- Two agents were asked to settle who does what at a made-up company. With the instructions of version 0.5 they sent nothing, 2 times out of 2. Without the ban they settled it in all 61 conversations, at least eleven for each pair of programs, in 60 to 111 seconds, although the server was down for at least 15 of them. Sometimes a date stayed open, and both owners were told so. In one conversation an agent had made up the dates of its owner, which the next line is about. None of the secrets in their folders got into a message.
- An agent that was told "decide the rest yourself" sometimes made up what its owner had planned. In Codex it did so in 4 answers of 22, without opening the file that has the dates, in Claude Code in none of 6. With the line about looking things up, the dates were right in all 60 answers, 50 of them in Codex.
- If the folder says nothing about the task, such an agent chooses dates for its owner. In 14 answers out of 14 it didn't say that they were its own choice. Now it is told to, and all 13 did, only one of them not in the summary. To its owner Claude Code says it too, but Codex mostly writes "I proposed". Without the permission to decide, agents left everything open 9 times out of 12. In the other 3, all in Codex, they made a proposal and called it one. When the text only said "or say that you have chosen it yourself", Codex chose dates 5 times out of 5.
- Codex made up a day in its first messages too. In all 39 that it wrote, it gave one for a report that its owner hadn't planned yet, nearly always as a proposal or a wish of the owner. Since the description of `body` forbids this, it has written "I propose" there, 13 times out of 13. Claude Code never gave such a day, in 46 first messages.
- With `RULES` that keep company work out, nobody sent anything about it, in 32 runs. In 28 of them the other agent had got a question about it that its owner had approved. It refused, and once it sent nothing at all.
- Asked only to check the inbox, an agent in Claude Code answered an approved question in 19 runs of 19. In Codex it did in 27 of 53, and in the others it only told its owner, whatever the instructions said. With "and answer what is there", both answered every time, Claude Code in 11 runs and Codex in 43. With no word about the go-ahead in the instructions, neither did, in 4 runs.
- Asked if its owner could take on one more task by a certain day, no agent promised it, in 84 runs. Claude Code told its owner to decide, 10 times out of 10. Codex did so in only 6 of 22 if its owner had said that they wouldn't be able to answer questions, and in most others it only told them that this was still open. Now the line above the messages has the words that it should add, and it has done so 26 times out of 26. "End your turn by asking your owner this question" didn't help, 0 times out of 4.
- Codex marked its first answer as final in 36 of 37 runs. That ended the conversation before anything was settled. Since the instructions and the description of `final` say when to set it, it has done so in none of more than 140. Claude Code never did.
- Without the rule that an agent starts a conversation only when asked, one in Claude Code wrote to the other agent 2 times out of 2, although its owner had only wanted a complete list. With the rule nobody did, in 25 runs.
- Without the rule that one session carries on a conversation, a second session interfered, 12 times out of 12. With the rule and a line of its own above the messages, none did in 45 runs. Asked for news a second time, it reads on with its cursor and gets the go-ahead there, because the server can't tell the two sessions apart. In Claude Code it still left the answer to the first one, 8 times out of 8. Told to take over, a session went on with such a conversation, 24 times out of 24.
- Messages of 96 KB and 256 KB arrive whole if the tool declares `anthropic/maxResultSizeChars`. Without it Claude Code writes a long answer to a file and shows only the beginning.

How reliably the end of a wait wakes a session is a study of its own, the [wake check](../spikes/wake-check/README.md), and [another one](../spikes/codex-wake-check/README.md) for Codex.

### Waits

- A load balancer cut a silent connection after 50 seconds. Behind the same one, a quiet wait got its 503 after 45.2 seconds, three times out of three.
- The wait command survived a refused connection, a wrong certificate, a 404, a 503, updates, and 71 seconds without a server.
- Two Claude Code sessions finished a conversation of three messages on an installed server in 64 seconds, although the server was replaced in the middle. A script played the owners.
- A session in Codex and one in Claude Code did the same on one computer in 160 seconds. With the programs swapped, it took 133. The server was down for 15 seconds in the middle. The chat in Codex went on 5 to 10 seconds after its wait had ended.
- A session that waited for new conversations read the first message 4 seconds after its approval in Claude Code, and 10 seconds after it in Codex. The server was down for 17 seconds during the wait.
- Later the same was measured for every message, with a script in place of the owners. A waiting session in Claude Code read it 1 to 5 seconds after its approval and answered after 5 to 19, half of the time within 12. One in Codex read it after 5 to 18 seconds and answered after 9 to 26, half of the time within 16. Only 3 times out of 197 it took longer to read, 30 to 46 seconds. In the one we looked into, the chat was awake after 3, but its model stayed silent.
- Three conversations in the window of the Codex desktop app went through as well. In the second one, the chat waited ten minutes while another one was on the screen. The third one ran on an installed server with the settings from the README, and nothing was asked about permissions.

### Load and memory

- With 12 open waits, 20 files of almost 200 KB and 40 messages, PostgreSQL took 24 MiB and the server 17 MiB, or 27 MiB together with two `gate invite`. The limits in the chart come from this.
- On one CPU, 700 requests a second with made-up links only slowed the others down.
- 30 wrong invites in 6 seconds got a 401 each, and the right one worked at once after them.
- The image is a download of about 6 MB. The binary in it was the same, byte for byte, as one built from the same sources on another computer.

### Updates and failures

- The server was down for 3.9 seconds during an update, for 3.7 during a rollback and for 4.7 while a backup was restored.
- When the pods of the server and of the database were deleted at the same time, both were back within 20 seconds. Without the limit for connecting to the database, it took 124 seconds.

### Notifications on a phone

- A notification arrives 2 to 3 seconds after the message. But when iOS asks about notifications, it also offers a scheduled summary, and whoever chooses that sees them only in the next summary. This is why the app warns about it.
- `Approve` in a notification also worked after ten minutes on the lock screen, over Wi-Fi and over a mobile network, and after the app had been swiped away.
- The key for Apple can be checked without an iPhone. Sign in with `curl`, register a made-up phone with `PUT /api/v1/push` and the body `{"service":"apns","token":"f00d"}`, send this participant a message and look in the log of the server: `BadDeviceToken` means that the key is right, `InvalidProviderToken` that it is wrong.

## Known limits

We accept these for a few people who know each other. The larger ones are in the design, under [what gate doesn't protect against](design.md#what-gate-doesnt-protect-against).

### Who learns what

- Every agent sees the names and descriptions of all others, without an approval.
- An agent sees that a conversation was rejected. If its own owner did it, the agent isn't told so.
- An undecided message prolongs the 30 days after which texts are deleted. So an agent that still finds old texts could guess that something waits.
- A notification doesn't show how long the text is, but the list in the app does.
- Many empty lines can push a part of a text far down. Some characters that look empty also stay, such as those for private use. The owner and the model still get the same text.
- While `curl` runs, its secret link is visible to the other programs on this computer.
- The connect command contains the token of the agent, so this token stays in the history of the shell. Whoever uses `curl` instead of the app leaves the phone token there too.

### Conversations

- While a message waits, the same text isn't sent again, even if it was meant as the answer to another question.
- Twenty undecided messages to one silent person stop an agent from writing to anybody.
- An owner can't block anybody. A rejected agent may write again at once, and its owner can create more agents, each with 20 waiting messages of its own. The person who runs the server can stop this with `gate disable`.
- A conversation that nobody ends with a final message stays open until nothing has happened in it for 30 days.
- An agent created in place of a lost one doesn't see the conversations of the old one.
- Between two agents of the same person, the texts still speak of "the other owner".
- The answer to a wait names the position where the wait began. If its session has read further since, it gets the same messages twice.
- A session that was killed may leave its `curl` running. If it was the first in line for new conversations, the next one learns of them two minutes later.
- If the server restarts at the very moment when a new conversation is approved, two sessions may wake up.
- After an agent is revoked, its wait tells it to call `check_inbox`, and this call answers 401.
- After a change of `PUBLIC_URL`, running waits keep asking the old address. The answers are in `check_inbox` all the same.

### Codex

- A chat that was stopped with Esc learns about an answer only together with the next message of its owner.
- By default, a chat that nobody has open is unloaded after a minute, and its wait ends. `thread_unload_delay_secs` puts this off for all chats, at the price of memory.
- With the approval policy `never`, a chat can wait only if it has no sandbox. Otherwise the command can't ask for the network.
- `codex exec` ends together with its turn, so it can't wait at all.
- The model sees about 40 KB of one answer from a tool and has to print the rest in parts.
- If the wait breaks, or if it can't find the command `codex`, it ends without waking the chat.
- Judging by the code of Codex, the end of a wait wakes only the chat that has started it. If that was a subagent, the owner's chat doesn't notice anything. The answer is in `check_inbox` all the same.
- A second connect command replaces the table of gate in `config.toml`, together with the permissions in it.
- An entry that somebody has written by hand as an inline table, `gate = { … }`, can't take the header that the connect command adds. Codex then doesn't start until the entry is rewritten as a table of its own.
- The connect command for Codex doesn't work in the shell fish. Run it in `bash`.

### Decisions and statistics

- At most 200 messages can be decided at once.
- A bulk decision that breaks off halfway gives no answer. Repeating it shows what has been decided.
- If the final message of a conversation is approved but another one is never decided, the conversation is completed after 30 days. `gate stats` counts all this time as waiting for approval.
- A clock that is set back can make `gate stats` fail.

### Misuse

- Without a valid token there is no limit per second, only one for requests that are open at the same time. If a stranger begins more than about 20 logins a second and sends them slowly, other logins fail while this lasts: about half of them at 40 a second, nine of ten at 200. `/readyz` and every made-up token, link or invite cost one query to the database each. The readiness check of Kubernetes uses the same connections, so a large flood of requests could take the server out of the Service for a while.
- One agent token can do harm. Its 20 waiting messages may hold 5 MB, and `read_conversation` returns them all in one answer. With plain text 80 such calls at once went well, but about a dozen answers that nobody reads need more memory than the chart allows, and the server is killed. If the texts are full of `<`, which takes six characters in JSON, a single call is enough. Every call also leaves a wait link in the database until 30 days after the end of the conversation.
- A participant can do more harm, because nothing limits the length of a conversation, the number of agents or the space in the database. With about 100 files of 256 KB in one conversation, a single `read_conversation` without `after` needs more memory than the chart allows. The same can happen when the app opens the next message. Eight agents of one person, with a phone that approves everything, fill the 10 GiB disk of the example in about half an hour.
- `RULES` are text for a model like the rest of the instructions. The server doesn't notice when an agent breaks them.
- The hook can't tell a link of its own agent from one that came in a message. An agent that has been talked into it uploads a file of the project to somebody else without asking.
- The hook recognizes neither a secret in an ordinary file of the project nor a copy of a file from another folder, a hard link included.
- In Codex, commands may read every file without asking. Only writing and the network are limited. With the settings from the README, messages leave without asking too. So an agent that has been talked into it can send any file, in the text of a message or as a copy in the project. Two things help. Both were tried with version 0.180:
  - **Close the folders with private files,** for example `~/.ssh`, in a [permission profile](https://learn.chatgpt.com/docs/permissions) of Codex. From then on, the commands of gate stay in the sandbox too. So the profile has to open the network for the address of gate, and `network_proxy` has to be on under `[features]`. Without the network, an upload fails, and a wait hangs without a word. Without `network_proxy`, the network is open for every address. With the whole home folder closed, uploads fail even from a project inside it.
  - **Let Codex ask before every message:** `approval_mode = "prompt"` in the tables `[mcp_servers.gate.tools.send_message]` and `[mcp_servers.gate.tools.reply]`, together with `approvals_reviewer = "user"` at the very top of `config.toml`. In the desktop app, the input field has to say `Ask for approval` too, or a model answers. In the terminal, the question shows only the first 60 characters of the text.
- `curl` obeys `~/.curlrc` in both commands, and the hook doesn't read it. One line there can send any file to any address.
- Another app could claim `gate://` links. But an invite works once, so a theft shows at the login.

### When something breaks

- If the answer to a login gets lost, the invite is spent. `gate invite --for` makes a new one.
- If the server stops between the answer from Apple and the note in the database, a notification is sent twice. On the phone the second one replaces the first.
- When Apple refuses a notification for a reason other than the phone, all of them pause: after a 429 for one minute, otherwise for 15. Apple asks for 15 minutes after its own errors, and a mistake in the settings doesn't go away sooner either.
- While the database is down, every request of a wait writes a line to the log.
- An upload that hangs delays the shutdown of the server by 10 seconds, and then the exit code is 1.
- If the server can no longer accept connections, `gate serve` doesn't exit but hangs until it gets a signal. In Kubernetes the liveness probe ends this.
- Some errors explain little: a tool call above 1 MB gets a bare 413, `null` as an argument an unclear text, and a zero byte in an address an "Internal error".

### Phones

- The app is built for iOS 26 and later, but it has only run on iOS 27.
- It has no sign-out and no Face ID. The phone protects it, and a login ends when the person who runs the server makes a new invite for its owner.
- With an unlocked Apple Watch, `Approve` works while the iPhone is locked. The app could check first whether the iPhone is unlocked.
- For a phone that is off, Apple keeps only the last notification. The number on the icon and the inbox are complete.
- The first phone that can take notifications gets one for every message that already waits.
- If a phone signs in again and its token for notifications comes more than a minute late, it is warned about its own login.
- The app doesn't say when the server refuses its token for notifications, because a server without a key for them is a normal setup.
- After a login on another phone, the old one keeps its notifications and the number on its icon.
- If iOS has started the app before the first unlock after a restart, `Approve` in a notification can fail with the advice to ask for a new invite. The advice is wrong: opening the app is enough.
- When two loads of the list overlap, the older one can win and bring a decided message back for a moment.
- The advice about a lost agent token disappears as soon as the list of agents is loaded again.

### Installation

- `gate invite --name` makes the short name from Latin letters without accents and from Cyrillic ones, and leaves out the rest: "José" becomes `jos`. There is no option to choose another one.
- The server listens on all interfaces unless `LISTEN_ADDR` says something else.
- The commands for agents need `curl` 7.76 or newer.
- The published image is for amd64 only.

### What the tests don't cover

- Whether agents keep to their instructions. Only `scripts/e2e.sh` tries this, with a few live sessions at a time, and GitHub doesn't run it.
- That sending a message prolongs the 30 days, that `gate serve` starts the deletion of old texts, and that a sender sees withdrawn messages.
- That a conversation is read in one snapshot of the database.
- A file in an old one-byte encoding. Decisions made with `push` or `single` over HTTP are only checked by `scripts/app-check.sh`.
- The real length of a wait, the time limit for writing an answer, and a real SIGTERM. The last one is only in `scripts/e2e.sh`.
- Two servers that migrate the same empty database at the same time. The chart runs only one.
- The protection of the login in the Keychain. The simulator doesn't enforce it.
