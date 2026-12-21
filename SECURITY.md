# Security

## Reporting a vulnerability

Please report security issues privately, through GitHub's **Report a vulnerability** button on this
repository's Security tab, not in a public issue. Include what an attacker needs (network position, a
paired device, a shared Group, code running as you) and what they get.

## What Hammock protects, and what it doesn't

Hammock runs as you, and so do your panes and agents. Its boundaries:

- **The network.** Remote access listens only on the networks you choose (ADR-0016). Every device and
  computer signs in with a key pinned at pairing or linking, over TLS 1.3 pinned to the host's certificate.
  Before signing in, a connection can only say hello, pair (with a single-use, expiring secret) or sign in,
  once.
- **Shared Groups.** A Viewer can watch; a **Driver can run any command as you** on the host. A linked
  computer has full control of yours and you of it. Removing someone or stopping sharing ends their
  streams at once.
- **Agents.** Agents in panes are scoped (`internal/daemon/caller.go`): they read your Groups and control
  what they open, and ask you before touching anything else. Answering those requests, pairing, sharing,
  linking, remote access, SSH setup and saving schedules are done directly only in the Hammock app,
  identified by its code signature, which it proves on each connection with a Mach message (checked by the
  kernel's audit token for the message, bound to the connection's own process), not by the socket's peer,
  which a process can fake by exec'ing a signed program in its place. Asked from anywhere else (`hmk` in a shell or a terminal, the TUI, a
  program outside Hammock), they ask you first: allow once in the app or on your paired phone; nothing
  answers its own request. Hammock doesn't take where a process runs (its parents, terminal or ssh
  session) as proof that it's you, since a program of yours chooses all of those. Until anything could ask
  you (nothing ever paired or linked, the app never opened), a terminal of yours does them directly, and
  the first device paired after that is told; once the app has been open, they wait for you to open it. Any other program that talks to Hammock (one left running in the
  background, a launchd job, an agent outside Hammock) is scoped as an agent. This is a guardrail for
  well-meaning agents, not a sandbox: anything running as you can, in the end, do what you can (type
  into your shell, drive the app through accessibility, edit your shell's startup files or Hammock's
  state, or read its `identity.key` and sign in to your linked computers as this one: a linked computer
  is trusted like an SSH key, and like `~/.ssh`, anything running as you can read it). For a real boundary use your agent harness's sandbox.
- **The Hammock Key.** It signs only when you approve, with Touch ID here or from a phone you let approve,
  and its helper takes requests only from Hammock's daemon (checked by the kernel's audit token for the
  message, not by a pid), so an agent can't run it to skip the daemon's rules. Its prompts say in its own
  words what will be signed, created, deleted or allowed, and name each device it would let approve by its
  key's fingerprint. You can also approve for longer: a rule, made with Touch ID or a phone's approval, for one
  kind of signature (an SSH login as one user, or git signing) from the agents or your own programs in one
  Group, for at most a day, or, for git's logins and signing, until you end it. The helper keeps each rule
  and checks the kind from what's signed; which Group a pane is in is the daemon's word, and it neither offers nor
  uses rules in a Group shared with Drive members, who can type in its panes. A rule for logins
  lets what it covers do anything that login allows, as what's done once logged in isn't part of what's
  signed.
- **Screen sharing.** Its helper holds Screen Recording and Accessibility, so it serves only the daemon that
  started it: it gets a secret from that daemon over Mach (checked by the kernel's audit token for the message,
  not by a pid or the socket's peer, which a process can fake by exec'ing a signed program in its place), and
  every connection must answer a fresh challenge with it. Started by anything else, it doesn't run.
- **Pane holders.** Each terminal pane's program runs under a holder process, which serves only the daemon of
  its own state dir (whoever it serves can type into and read the pane): on a Mac the daemon proves each
  connection with a Mach message (checked by the kernel's audit token for the message, bound to the
  connection's own process, which must also be the signed hmkd holding the state dir's locks), not by the
  socket's peer. Holders started by builds before that, until their panes are restarted, and every holder on
  Linux, check the socket's peer, which a process of yours can fake: a speed bump, not a boundary.
- **Notifications.** Push payloads are end-to-end encrypted per phone; the relay (`relay/push`) sees
  device tokens, ciphertext, keyed-hash tags and the category. Live Activities, off unless you turn
  them on, are the exception: Apple draws an iPhone's from its content, so with them on the relay
  sees agent names, Groups and what they're doing as they pass. Android's stay encrypted.
- **Untrusted output.** Terminal output, web pages and transcripts are untrusted: links that would open
  something other than a web page ask first, and names from other computers are stripped of control
  characters.

See [docs/tech-spec.md](docs/tech-spec.md) §5.6, §8, §9 and §12 for the details.
