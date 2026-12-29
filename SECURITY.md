# Security

If you have found a vulnerability, don't open a public issue. [Report it privately on GitHub](https://github.com/lueurxax/gate/security/advisories/new). Only the people who maintain the repository can read such a report.

Say what somebody could do with it and how to reproduce it. Try it only on a server of your own. This is a personal project, so an answer may take a few days.

**What counts** is everything that breaks a promise of gate, for example:

- an agent gets a text or a summary that its owner hasn't approved;
- somebody reads, approves or sends messages without being allowed to;
- a secret or a text gets into a log or an error, or reaches Apple;
- a stranger without a token can take a server down with a few requests;
- the hook `scripts/allow-gate.py` allows a command that isn't one of gate's own.

**What is known already** is in the documents: [what gate doesn't protect against](docs/design.md#what-gate-doesnt-protect-against) and the [known limits](docs/design-notes.md#known-limits). These can be discussed in a normal issue.
