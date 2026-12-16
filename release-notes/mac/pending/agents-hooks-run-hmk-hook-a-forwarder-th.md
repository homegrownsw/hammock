tag: INTERNAL
date: 2026-12-16
Agents' hooks run hmk-hook, a forwarder that links only the standard library, in place of hmk hook: about 4 ms a hook instead of 40-50, two per tool call. Reinstalling hooks moves existing ones over; hmk hook still works.
