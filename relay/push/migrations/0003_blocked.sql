-- Migration number: 0003 	 2026-11-30
-- Senders a phone has turned away: a computer it forgot, which may not have
-- heard (it was off, or out of reach). sender is a keyed hash the computer
-- sends with each push (pushTag(key, "sender", "mac") in the daemon), made
-- from the push key that phone and computer share, so the relay can match
-- them but can't tell computers apart across phones. A send from one
-- answers 404, as for an unknown phone, and the computer stops.
CREATE TABLE IF NOT EXISTS blocked (
  id TEXT NOT NULL,
  sender TEXT NOT NULL,
  created TEXT NOT NULL DEFAULT (datetime('now')),
  PRIMARY KEY (id, sender)
);
