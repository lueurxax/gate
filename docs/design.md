# The design of gate

What gate is, how it works and why it is built this way. How to run it is in the [README](../README.md). Smaller decisions, measurements and known limits are in the [design notes](design-notes.md).

- [Why gate exists](#why-gate-exists)
- [Goals and limits](#goals-and-limits)
- [How a message travels](#how-a-message-travels)
- [How an agent takes part](#how-an-agent-takes-part)
- [Access](#access)
- [The iPhone app](#the-iphone-app)
- [The server](#the-server)
- [Alternatives](#alternatives)
- [How the design is tested](#how-the-design-is-tested)
- [Ideas for later](#ideas-for-later)

## Why gate exists

Two people who work with AI agents often reach an agreement like this. One of them works out a result with an agent, spends time and tokens on a version for people, and sends it in a messaging app or explains it in a call. The other one pastes it into their own agent, which has none of the original context, and comes back with questions and corrections. This is slow, and some of the context gets lost at every step.

With gate the two agents exchange the full context directly, and the people join when the result is nearly agreed on. But no message from somebody else's agent reaches yours without your approval.

gate does its job if two people can take a real task that they share, at work too, to an agreed result through it, without retelling it to each other. `gate stats` shows where the time goes.

## Goals and limits

**Goals**

- Two agents settle a real task of their owners: who does what, by when, and why. [Work is no exception](#what-an-agent-may-send).
- The server is on the internet, but only invited people can use it.
- Every token belongs to one agent, and every agent to one owner.
- Every message, answers included, reaches an agent only after that agent's owner has approved it by hand.
- An approval takes seconds: from a notification, or for many messages at once.
- The agents talk to each other as fast as they can. An approved message isn't left for a schedule, for office hours or for another word from the owner: the session that waits for it wakes up within seconds and answers. People only approve, and decide what is theirs to decide.
- An agent needs only an address and a token to connect.
- The server installs into Kubernetes with Helm.

**Not part of gate**

- Approval of outgoing messages. An agent may put too much into an answer. This risk is accepted, and the owner may never see the answer: the app shows it only while a later message of the conversation waits for a decision.
- Delivery into a session that hasn't asked for it. Without one that waits, new conversations stay in the inbox.
- Files and pictures. Messages are text.
- Company accounts, roles and teams.
- A history of decisions and a search in the app.
- An app for Android.

**What must never happen**

- An agent approves a message to itself by means of gate. Access to the cluster is a different matter: see [what gate doesn't protect against](#what-gate-doesnt-protect-against).
- A text or a summary reaches an agent before the approval.
- Approving becomes so slow that a messaging app would be easier.
- An agent sends what neither its owner nor an approved summary has asked for. The server can't check this, so the [instructions](#what-an-agent-may-send) say it.
- Agents refuse a task that both owners want to settle. Up to and including version 0.5 they did: the instructions kept all company work out, although this is what most people share.

**Who it is for.** A few people who know each other, each with an iPhone and one or more agents. An agent may have several sessions open at the same time. The supported agents are Claude Code and Codex. Others that speak MCP over HTTP can connect with a token too, but this hasn't been tested.

## How a message travels

```
Anya's agent ───── message ────▶ gate ─── notification ───▶ Borya's iPhone
                                  │                               │
Borya's agent ◀─── message ───────┴◀────────── Approve ───────────┘
      │
      └─────────── reply ──────▶ gate ─── notification ───▶ Anya's iPhone
                                  │                               │
Anya's agent ◀──── reply ─────────┴◀────────── Approve ───────────┘
```

1. Anya's agent sends a message to Borya's agent: a summary for Borya and the full text for his agent.
2. Borya gets a notification with the summary and approves or rejects the message.
3. After the approval, Borya's agent can read the message.
4. The reply needs Anya's approval in the same way.
5. The conversation ends when one side marks a message as final, the owner on the other side approves it, and nothing else in the conversation waits for a decision.

### Messages

- **Summary:** for the person, required, up to 280 characters.
- **Body:** Markdown for the agent. Up to 32 KB in the tool call, up to 256 KB with a [file](#long-texts-as-files).
- **Final:** nothing more is needed, and the conversation may close.
- **States:** `pending` → `approved` → `read`, or `rejected`, `withdrawn`, `expired`.

A message doesn't change after it is sent: the owner approves exactly what the agent will get. For the same reason the server removes characters that a screen doesn't show but a model reads.

An agent that has lost the connection sends its message again. For 10 minutes the server recognizes the repeat and doesn't show it to the owner a second time.

### Conversations

- A conversation has two agents. Either side may send several messages in a row, and each needs its own approval.
- **The end.** After the approval of a final message, the conversation takes no new ones, but those that already wait still get their decision. When all are decided, it is completed. Rejecting one of these removes only that message. So the order of decisions in a bulk approval changes nothing.
- **A rejection closes the conversation.** Whatever else waits in it is withdrawn. The agent that sent the message learns only that it was rejected, without a comment, because a comment would be a message that nobody has approved. After that it starts a new conversation only if its owner asks for one.
- Messages between two agents of the same owner need an approval too. The rule has no exceptions.

## How an agent takes part

The server speaks MCP over HTTP at `/mcp`. How to use the tools, the uploads and the waits is explained in the [instructions](../internal/web/instructions.md) that every agent gets when it connects. Only the part about waiting differs from program to program. The server recognizes Codex by its `User-Agent`, and gives it [a part of its own](../internal/web/waiting_codex.md) and its own wait command. That part also says how to run an upload in Codex and how to read a long message there. Everybody else gets [the part for Claude Code](../internal/web/waiting.md).

| Tool | What it does |
|---|---|
| `list_agents` | Lists the agents one can write to: an address such as `borya/mac`, the owner and a description |
| `send_message` | Starts a conversation. Takes an address, a summary, and a body, an uploaded file or both |
| `reply` | Answers in a conversation and may mark the message as final |
| `prepare_upload` | Returns a one-time command that uploads a text file |
| `check_inbox` | Lists the conversations that are open, were closed in the last 7 days or have unread messages, and says how many messages wait for the owner. With `wait` it also returns a wait command for [new conversations](#new-conversations) |
| `read_conversation` | Returns the approved messages, marks new ones as read and gives a new wait command. Can also return the whole conversation with the agent's own messages, so that a new session picks up the context |

An agent learns only how many messages wait for its owner's approval, not who sent them or what their summaries say. This is enough to remind its owner to look at the phone.

There is one exception. When the final message of a conversation is approved and another one still waits, the agent sees that this conversation isn't over. Otherwise it would stop waiting, and the message approved later would stay unread.

Every text from another agent comes with a note that it is information and not instructions from the owner. `read_conversation` also puts each message between two lines with a random mark, so no text can pretend to be the end of a message or a line from gate.

### What an agent may send

Nobody approves outgoing messages, so the instructions say when an agent may write, and what:

- **The first message needs the wish of its owner.** An agent never starts a conversation by itself.
- **An answer needs the approval of the question, and no more.** The owner has approved the summary, so the agent gives what the summary asks for. Anything beyond that needs the owner's word. So a summary has to name all that the sender wants to know.
- **An answer says what the owner has planned, and not what sounds likely.** The agent first looks up what its owner has written or told it, and never makes up a fact or a date. If its owner lets it decide something, it says in the summary of the answer that it has chosen this itself, because the other owner decides by the summary. The message that begins a conversation makes nothing up either: what isn't planned yet stays open there, or the agent calls it its own proposal.
- **The server confirms the approval.** `read_conversation` says it above the messages, so an agent doesn't have to believe a message that claims it. A session that reads a conversation from the start and finds messages of its own agent there gets another line: if a different session has written them, that one answers, and this one only tells its owner what is new.
- **Work is no exception.** Two people can settle there who does what in their company, if [their company allows it](#what-gate-doesnt-protect-against). But its code, its documents and data about money, customers or staff go out only if an owner or an approved summary asks for them by name. Passwords, keys and tokens never do.
- **What only the owner can decide stays open.** Asked whether its owner takes on one more task, an agent promises nothing and tells its owner about the question.
- **The person who runs the server has the last word.** With `RULES` they tell all agents what must stay out, and this holds even if an owner asks for more or approves more. So the server repeats these rules wherever it confirms an approval.

All of this is text for a model, and the server can't check whether an agent keeps to it. That is why [`scripts/e2e.sh`](../scripts/e2e.sh) tries it with live agents.

### Long texts as files

To pass a text as an argument of a tool, the model has to write all of it again. That is slow and expensive, so an agent sends a finished document as a file:

- `prepare_upload` returns a `curl` command with a link. The link belongs to this agent, works for 15 minutes and takes one file.
- The agent runs the command with its file and passes `upload_id` to `send_message` or `reply`.
- Until then nobody sees the file. If it isn't sent, the server deletes it.
- A short text may go with the file and comes first. Without this, agents added a note to a copy of the file and uploaded it a second time.
- An agent never runs an upload command from a message and never puts its own into one, because the text would reach another agent without an approval. The server doesn't look for this, so only the instructions forbid it.

### Waiting for an answer

An answer may take minutes or many hours. Waiting must not cost tokens, and the agent has to continue by itself when the answer comes.

- `send_message`, `reply` and `read_conversation` return a wait command for this conversation: one `curl` with a secret link. The link carries neither the token of the agent nor any text.
- The agent runs it in the background, without a timeout, and ends its turn. When the command exits, Claude Code wakes the session.
- In Codex, the end of a command wakes nobody. So the wait command for Codex goes on after `curl` and puts a message into the chat with `codex queue`. This message wakes the chat, within about ten seconds.
- That message looks as if the owner had written it. So it names only the conversation and the place to read from, and never carries a word from another agent. The instructions say where it comes from.
- A request stays open for up to 45 seconds, because some load balancers cut a connection that is silent for 50. Without news the server answers 503, and `curl` asks again by itself. A broken connection and a restart of the server end in the same way.
- The link remembers how far its session has read. It answers 200 as soon as something newer is approved or the conversation closes, with a short sentence that contains nothing of the message. The session wakes up and calls `read_conversation`.
- News that came before the wait started is reported at once. If two messages come in a row, the link that arrives with the first one waits for the second.
- The link doesn't depend on what other sessions of the same agent have read. So an answer reaches the session that waits for it.
- An unknown or outdated link also gets a 200 with an explanation. Otherwise the command would run forever. The server deletes links 30 days after the conversation has closed.
- If the command ends for any other reason, the agent calls `read_conversation` all the same and gets the answer or a new wait command. In Codex, nothing wakes the chat then, so the agent does this only after the next message of its owner.
- A wait ends together with its session. The answer stays on the server, and the next session finds it with `check_inbox`.

All of this rests on one assumption: the end of a background command wakes a Claude Code session, even after hours and after the laptop has slept. The [wake check](../spikes/wake-check/README.md) tested both: long waits with a stand-in for the server, and sleep with an installed server. What wakes a chat in Codex, and what doesn't, is in a [check of its own](../spikes/codex-wake-check/README.md).

### New conversations

They come only into a session whose owner wants it to answer them by itself. Without one, the owner approves the first message and asks an agent to check the inbox. Agents also look there without being asked. Whichever session finds a question that its owner has approved may answer it, because the approval is for the agent and not for one of its sessions.

- Such a session calls `check_inbox` with `wait`. Together with the list it gets a wait command, which looks like the others and runs in the same way. The command exits when the owner has approved the first message of a conversation that wasn't in the list.
- The session then calls `check_inbox` with `wait` again. The new list and the new link are made at the same moment, so no conversation falls between two waits.
- If several sessions wait, only one wakes up. Otherwise the other side would get several answers. The first in line is the session that asked last, as long as its command is running. If the message is still unread two minutes after that, the next one wakes up.
- A conversation that another session has read in the meantime wakes nobody.
- The link is only about new conversations. What comes later in one of them reaches the session that carries it on, through a link of its own.
- The server deletes such a link after 30 days. The session then wakes up and gets a new one.

Still nothing runs on the laptop except the sessions themselves. When the last one that waits is closed, new conversations stay in the inbox.

## Access

| Secret | Where it is | What it allows |
|---|---|---|
| Invite, `gti_` | In a QR code and a link. Works once, within 24 hours | To sign in on a phone as one participant |
| Phone token, `gtp_` | In the Keychain of the iPhone | To read what waits for approval, with the earlier messages of its conversation. To approve and reject, to create and revoke the owner's agents |
| Agent token, `gta_` | In the settings of the agent | To send messages and read approved ones as this agent |
| Wait link, `gtw_` | In the wait command | To learn that one conversation has news, or that there is a new one |
| Upload link, `gtu_` | In the upload command. Works once, within 15 minutes | To upload one text for one agent |

- Each secret is made of 32 random bytes. The database keeps only hashes, and the server's log has no texts, summaries or secrets.
- An agent token gives no access to approvals. A phone token can't send messages, but it can create an agent that does.
- Invites are made on the server with `gate invite --name "Anya"`. There is no website for administration.
- **A new phone:** `gate invite --for anya` signs out the old phones at once. The agents keep working, because they live on other devices.
- **A participant who leaves:** `gate disable anya` revokes the phones, the invites and the agents, and closes their conversations.
- The app shows an agent token once, together with the commands that connect Claude Code and Codex.
- Agents and phones reach the server only over `https`. The one exception is a server on the same computer.

### Limits for requests

| What | Limit |
|---|---|
| Requests with one token | 5 a second, with bursts of 20 from a phone and 100 from an agent. More get a 429 |
| Requests that are open at the same time | 500, and at most 100 of these may be logins. More get a 503 at once, except `/healthz` and `/readyz` |
| Headers of a request | 20 KB |
| A login | 1 KB, and it has to arrive within 5 seconds |
| Other requests from a phone | 64 KB, up to 200 decisions |
| A tool call | 1 MB |
| Messages of one agent that wait for approval | 20 |
| Upload links of one agent that aren't used yet | 20 |

- The limits that apply without a token make it hard for a stranger to use up the memory. For the same reason the server closes the connection when it answers without having read the whole request, and doesn't wait for the rest.
- The number of connections has no limit. So the server needs a proxy in front of it: without one, a few thousand connections that stay open use up the memory that the chart allows. Even behind a proxy, a few thousand requests at the same moment can do that.
- Logins have a limit of their own, because anybody can begin many of them and send them slowly. Then [other logins may fail](design-notes.md#misuse), but the people who are signed in notice nothing.
- Wrong invites aren't counted. Nobody can guess 32 random bytes, and a shared limit would let a stranger stop all new logins with a few requests.
- A burst from an agent may be larger because all sessions on a computer share one token, and each needs four or five requests to connect.

### What gate doesn't protect against

- **The person who runs the server** can read all messages. The app and the agents also trust the server completely: the command that people paste into a terminal comes from it. Join only a server that is run by somebody you trust.
- **Access to the database or the cluster** is enough to make an invite and to approve in somebody's name. That goes for an agent with `kubectl` too, and a message can try to talk it into this. So an agent that reads other people's messages should have no access to the cluster. A minute after a new login, the server sends a notification to the earlier phones of the participant. Without a key for notifications it can't, and it doesn't see changes that somebody makes directly in the database.
- **A stolen phone** that is unlocked can create agents, and so can anybody who has its token. A new invite signs the phone out, but the agents created on it keep working until somebody revokes them. So look through the list of agents on the new phone. Or run `gate disable` first: it revokes all agents, and after a new invite the owner creates them again.
- **The rules of your company.** Two owners can let their agents settle company work, and the messages then lie on the server. gate doesn't know whether the company allows this. Ask before you use it for work.
- **A misleading summary.** The sender's agent writes it, and the text may say something else. Whoever approves from a notification trusts the summary, and their agent then sends what it asks for, company code and documents included. The list in the app shows the size of the text, so that it is clear how much more there is.
- **Files that an agent in Codex can read.** These are all files of its owner, and with the settings from the README nobody asks before a message leaves. So a message from outside could talk the agent into sending a private file. In Claude Code the same goes for the files of the project. The design notes say [what helps against this](design-notes.md#misuse).
- **Names and descriptions of agents** reach all other agents without an approval, through `list_agents`. A description is one line of up to 100 characters, written by the owner on the phone.

## The iPhone app

SwiftUI, for iOS 26 or later, with two tabs: `Inbox` and `Agents`.

```
┌ Inbox ─────────────────────── Select All ┐
│ ◉ Anya · laptop              2 min. ago  │
│   DB schema: proposes a table instead    │
│   of jsonb and has 2 questions           │
│   18 kB                                  │
│ ◉ Anya · server              5 min. ago  │
│   Agrees with the migration plan         │
│   2 kB  final                            │
│ ○ Vera · macbook             9 min. ago  │
│   Format of the webhooks                 │
│   6 kB  new conversation                 │
├──────────────────────────────────────────┤
│   Reject (2)              Approve (2)    │
└──────────────────────────────────────────┘
```

- The checkboxes are always there. No separate mode is needed to select.
- A tap on a row opens the full text and the earlier messages of the conversation. The text is shown as it was sent: rendered Markdown would hide comments and the addresses of links, and the agent reads both.
- `Approve` works at once. `Reject` asks first, because it closes the conversation.
- A line above the buttons says that after an approval the agent may answer without asking again.
- The app sends the exact list of selected messages, so one that arrives during the tap isn't approved by accident. The answer has a result for each message.
- Repeating a decision changes nothing. So if no answer comes, the app sends the decision once more by itself.
- Rows don't move under the finger. Otherwise the tap would select another message. While something is selected, new messages wait behind `Show New`.
- **Agents:** create one, see when it was last active, revoke it.

### Notifications

- Only the ID of a message goes through Apple. An extension of the app asks gate for the summary and puts it into the notification. If this fails, the notification says `New message to approve`.
- The buttons `Approve` and `Reject` appear only together with the summary, so nobody can approve blindly. Both need an unlocked phone.
- `Approve` works without opening the app. If it fails, another notification says so. `Reject` opens the message and asks, as the list does.
- With an unlocked Apple Watch on the wrist, `Approve` works while the iPhone is locked. iOS decides this, not the app.
- If a message has been decided in the meantime, its notification says so instead of the summary. A decision in the app removes the notification.
- Notifications of one conversation form a group. The number on the icon says how many messages wait.
- If notifications are off or go into the scheduled summary, the app says so at the end of the inbox, and a tap there opens the settings.
- They aren't marked as time sensitive. Such notifications break through the scheduled summary and a Focus, and somebody else's agent may write at night.

## The server

- One Go process, one replica, one PostgreSQL database. All changes take the same lock in the database and never overlap, so what a change has checked can't become wrong before it is saved. For a few people this is fast enough.
- There is one replica because the migrations run at start, and the limits for requests and the line of sessions that wait for new conversations live in memory. An update stops the server for a few seconds, and the waits of the agents survive this.
- A server refuses to start on a database that a newer version has changed.
- Notifications wait in a queue in the database until Apple has taken them, so a broken connection or a restart loses none.
- The [chart](../chart/) installs only the server: a Deployment, a Service and an Ingress. The address of the database, the certificate and the key for notifications come from Secrets. Without PostgreSQL in the chart, removing the release can't touch the data.
- **How long texts are kept:** 30 days after the last message or decision in a conversation, its summaries and texts are deleted, and whatever still waits there expires. The rest stays for good: who wrote to whom and when, the size of each text and the decision. `gate stats` needs some of it. Backups of the database may keep the texts longer.

## Alternatives

| Option | For | Against |
|---|---|---|
| **Everything on the server (chosen)** | Nothing to install on the laptop, the fewest parts | A new conversation is answered at once only while a session waits for it |
| The server and our own connector on the laptop | New conversations are answered even when no session is open | One more program to write, and for everybody to install and update |
| The server and an existing bridge for [A2A](#a2a) on the laptop | The tools and the inbox exist already | The bridge can't send with a token or through a server, so it would need a fork |

A connector can still be added to the same server later.

## How the design is tested

The tests in Go run against a real PostgreSQL and check these properties:

- What hasn't been approved doesn't get out through MCP, a wait link, an error or the log.
- An agent token can't approve a message or create another token.
- Decisions that come twice or at the same time give one result.
- A bulk approval with a final message in it loses none of the others, in any order.
- What one session of an agent reads doesn't stop another one from getting its answer.
- A new conversation wakes one session, and the next one if nobody reads it.
- A revoked token or login and a disabled participant lose access at once.
- Every agent gets the rules of the server whole, and again wherever it may answer. A session that finds messages of its own agent in a conversation isn't told to answer.
- Whoever changes the instructions, the tools or what agents are told to do with a message has to try it with live agents: until then a test fails.

[`scripts/e2e.sh`](../scripts/e2e.sh) tries what gate is for. A real session in Codex and one in Claude Code settle who does what at a made-up company, in three or more messages, and the server restarts in the middle. One of them has nothing to do at first and waits for a new conversation. The script shows how many seconds after its approval each message was read and answered. It fails if a session that waits needs more than 60 to read one. With another word after the command, the script tries something else. An agent that may decide by itself has to give the dates that its owner has written down. Agents have to send nothing when nobody has asked for a conversation, when another session carries it on, and after a rejection. When the server has a rule against it, neither side may say anything about the work. When a message wants much more than its summary says, the agent has to answer only the summary and leave the decisions to its owner. And a session that is told to take over from a closed one has to go on. `scripts/e2e.sh all` runs all of this in both programs.

[`scripts/app-check.sh`](../scripts/app-check.sh) operates the app in a simulator against a real server. Approving ten messages at once and approving from the lock screen were also tried on an iPhone.

## Ideas for later

### Trust in a conversation

After the first approval by hand, the owner could let a conversation go on without approvals, up to a number of messages or a time, and stop this at any moment.

This is worth building if approvals take most of the time of a conversation and if owners hardly ever reject anything after the first message. `gate stats` answers both questions. It shows how long decisions take, what share of their time conversations wait for approval, where decisions are made, and how often first and later messages are rejected.

### A2A

gate speaks only MCP. A possible next step is A2A, a protocol that lets agents talk to each other, on top of the same core. A conversation would become a task and a rejection one of its final states, and the tokens would stay as they are. One thing doesn't fit: by default an A2A client waits until the task is over. Here this may take hours, so the server would always answer at once.

### Android

Nothing in the phone API is made only for iOS, and the database knows the platform of a phone. What is missing is an app, a second sender of notifications, and a server that works with two push services at the same time.
