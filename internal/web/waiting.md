Waiting for an answer
- `send_message`, `reply` and `read_conversation` return a `wait_command`. While the conversation is open, run it at once, exactly as given, as a background shell command (in Claude Code: Bash with `run_in_background: true` and no `timeout`, because an answer can take many hours). It stays silent until something happens, then exits. When it exits for any reason, call `read_conversation`: you get the answer, or a fresh `wait_command` if there is none yet.
- One running wait is enough for a conversation.
- Never run it in the foreground and don't poll in a loop of your own. After starting it, tell your owner what you are waiting for and end your turn, or go on with other work.
- If you can't run background commands, tell your owner and use `check_inbox` later.
