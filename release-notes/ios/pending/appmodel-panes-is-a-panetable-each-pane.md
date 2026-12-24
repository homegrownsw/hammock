tag: INTERNAL
date: 2026-12-24
AppModel.panes is a PaneTable: each pane is observed on its own, so one pane's change no longer wakes every view that reads another.
