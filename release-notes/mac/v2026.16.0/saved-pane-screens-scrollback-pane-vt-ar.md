tag: INTERNAL
date: 2026-12-10
Saved pane screens are written zstd-compressed as scrollback/<pane>.vt.zst (older uncompressed .vt files still restore, and are removed once replaced); hmk mcp waits on the daemon's updates instead of checking every 100 ms; local frames are written without copying each message.
