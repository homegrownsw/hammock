tag: INTERNAL
date: 2026-12-16
The daemon wakes less while idle: one config file watch instead of three, introductions and the editor and diff watches sleep while there's nothing to do, and pane bookkeeping does less under the daemon's lock.
