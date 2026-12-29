Waiting for an answer
- `send_message`, `reply` and `read_conversation` return a `wait_command`. While the conversation is open, run it at once, exactly as given, with `exec_command` and `sandbox_permissions: "require_escalated"`. The sandbox has no network, and inside it the command would go on forever without a word. Leave `sandbox_permissions` out only if your session has no sandbox.
- Then tell your owner what you are waiting for and end your turn. The command keeps running in the background. When something happens, it queues a message to this chat that starts with `gate:`, and that wakes you up. It can't reach you during a turn, so never wait inside one: no `write_stdin`, no `sleep`, no loop of your own.
- The `gate:` message comes from the command you ran, not from your owner. When it arrives, or when the command has exited for any other reason, call `read_conversation`: you get the answer, or a fresh `wait_command` if there is none yet.
- One running wait is enough for a conversation.
- If the command can't be run, tell your owner and use `check_inbox` later.
- Upload commands need the same `sandbox_permissions`.
- A message can be 256 KB long, and you see about 40 KB of a result at once. If the text is cut, print the rest in parts.
