-- A routine or a run that was deleted never gives its number to another one.
CREATE TABLE routines (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  name          TEXT NOT NULL COLLATE NOCASE UNIQUE CHECK (name <> ''),
  prompt        TEXT NOT NULL CHECK (prompt <> ''),
  folder        TEXT NOT NULL CHECK (folder <> ''),
  session_label TEXT NOT NULL DEFAULT '',
  tab_name      TEXT NOT NULL DEFAULT '',
  agent         TEXT NOT NULL,
  model         TEXT NOT NULL DEFAULT '',
  mode          TEXT NOT NULL CHECK (mode IN ('oneshot', 'interactive')),
  reuse         INTEGER NOT NULL DEFAULT 0 CHECK (reuse IN (0, 1)), -- asks an agent that is there already
  schedule      TEXT NOT NULL DEFAULT '',           -- empty when it only starts by hand
  limit_seconds INTEGER NOT NULL DEFAULT 0 CHECK (limit_seconds >= 0), -- of a oneshot, or 0 for the Hub's own
  enabled       INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  added_by      TEXT NOT NULL DEFAULT '',           -- the agent's name, or empty for the user
  next_at       INTEGER,
  next_zone     TEXT NOT NULL DEFAULT '',           -- the time zone whose clocks next_at is by
  missed_at     INTEGER, -- the first start that was missed
  missed_count  INTEGER NOT NULL DEFAULT 0,
  last_window   TEXT NOT NULL DEFAULT '',           -- Rex's own ID of the tab of its last run
  CHECK (reuse = 0 OR mode = 'interactive'),
  CHECK (next_at IS NULL OR enabled = 1 AND schedule <> ''),
  CHECK (missed_count >= 0 AND (missed_at IS NULL) = (missed_count = 0))
) STRICT;

CREATE TABLE routine_runs (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  routine_id INTEGER NOT NULL REFERENCES routines ON DELETE CASCADE,
  -- Without foreign keys, since a run stays longer than its Hub run and its request.
  hub_run    TEXT NOT NULL DEFAULT '',
  request_id INTEGER,
  block_id   TEXT NOT NULL DEFAULT '', -- the agent's pane
  started_at INTEGER NOT NULL,         -- of a skipped one, when it was due
  ended_at   INTEGER,
  state      TEXT NOT NULL CHECK (state IN ('running', 'done', 'failed', 'skipped')),
  by_hand    INTEGER NOT NULL DEFAULT 0 CHECK (by_hand IN (0, 1)),
  error      TEXT NOT NULL DEFAULT '',
  answer     TEXT NOT NULL DEFAULT '',
  CHECK ((state = 'running') = (ended_at IS NULL))
) STRICT;
CREATE INDEX runs_of_routine ON routine_runs (routine_id);
CREATE UNIQUE INDEX one_run_at_once ON routine_runs (routine_id) WHERE state = 'running';

-- Said by a routine's agent, which has no name in the conversation.
ALTER TABLE posts ADD COLUMN by_routine INTEGER NOT NULL DEFAULT 0
  CHECK (by_routine = 0 OR by_routine = 1 AND author = 'unknown');
