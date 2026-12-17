-- Times are in seconds since 1970. A PID or a start time of 0 is unknown.

CREATE TABLE tabs (
  id            INTEGER PRIMARY KEY,
  instance_id   TEXT NOT NULL, -- of the Rex Server that has or had the tab
  session_id    TEXT NOT NULL,
  session_label TEXT NOT NULL,
  window_id     TEXT NOT NULL, -- Rex's own ID of the tab
  label         TEXT NOT NULL,
  position      INTEGER NOT NULL,
  ended_at      INTEGER,
  closed        INTEGER NOT NULL DEFAULT 0 CHECK (closed IN (0, 1)), -- for good, so it's never found again
  UNIQUE (instance_id, window_id),
  CHECK (closed = 0 OR ended_at IS NOT NULL)
) STRICT;

-- A member stays as long as its tab, so that its name is never given out again.
CREATE TABLE members (
  id       INTEGER PRIMARY KEY,
  tab_id   INTEGER NOT NULL REFERENCES tabs ON DELETE CASCADE,
  agent    TEXT NOT NULL,
  number   INTEGER NOT NULL CHECK (number > 0),
  name     TEXT NOT NULL AS (agent || '-' || number),
  role     TEXT NOT NULL DEFAULT 'plain' CHECK (role IN ('plain', 'hub', 'partner')),
  -- here: in its pane. away: the name waits for its owner. gone: for good.
  state    TEXT NOT NULL CHECK (state IN ('here', 'away', 'gone')),
  block_id TEXT NOT NULL DEFAULT '', -- the last pane, once it had one
  pid      INTEGER NOT NULL DEFAULT 0, -- away with 0: it ended with its tab or Rex, or never ran
  started  INTEGER NOT NULL DEFAULT 0,
  folder   TEXT NOT NULL DEFAULT '',
  UNIQUE (tab_id, agent, number),
  CHECK (state <> 'here' OR block_id <> '')
) STRICT;
CREATE UNIQUE INDEX member_in_pane ON members (block_id) WHERE state = 'here';

-- Agents say the numbers of threads, posts and requests, so none is used twice.
CREATE TABLE threads (
  id     INTEGER PRIMARY KEY AUTOINCREMENT,
  tab_id INTEGER NOT NULL REFERENCES tabs ON DELETE CASCADE
) STRICT;
CREATE INDEX threads_of_tab ON threads (tab_id);

CREATE TABLE posts (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  thread_id  INTEGER NOT NULL REFERENCES threads ON DELETE CASCADE,
  author     TEXT NOT NULL CHECK (author IN ('agent', 'user', 'unknown', 'raptorpack')),
  member_id  INTEGER REFERENCES members, -- the agent
  kind       TEXT NOT NULL CHECK (kind IN ('ask', 'say', 'answer', 'hold', 'note')),
  request_id INTEGER REFERENCES requests ON DELETE CASCADE, -- what an answer, a hold or a note is about
  text       TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  CHECK ((author = 'agent') = (member_id IS NOT NULL)),
  CHECK (kind = 'note' OR (kind IN ('answer', 'hold')) = (request_id IS NOT NULL))
) STRICT;
CREATE INDEX posts_of_thread ON posts (thread_id);
CREATE INDEX posts_of_member ON posts (member_id, created_at);
CREATE INDEX posts_of_request ON posts (request_id);
CREATE UNIQUE INDEX one_answer ON posts (request_id) WHERE kind = 'answer';

-- The asker, the thread and the time are those of the post that asks.
CREATE TABLE requests (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  post_id        INTEGER NOT NULL REFERENCES posts ON DELETE CASCADE,
  member_id      INTEGER NOT NULL REFERENCES members, -- who is asked
  state          TEXT NOT NULL DEFAULT 'pending'
                 CHECK (state IN ('pending', 'delivered', 'held', 'answered', 'failed', 'expired', 'cancelled')),
  changed_at     INTEGER NOT NULL, -- when it got this state
  hops           INTEGER NOT NULL CHECK (hops > 0),
  expires_at     INTEGER NOT NULL,
  -- The doorbell's two steps, and the agent process that has the typed line.
  pasted_at      INTEGER,
  pasted_pid     INTEGER,
  pasted_started INTEGER,
  sent_at        INTEGER,
  UNIQUE (post_id, member_id),
  CHECK ((pasted_at IS NULL) = (pasted_pid IS NULL) AND (pasted_at IS NULL) = (pasted_started IS NULL)),
  CHECK (sent_at IS NULL OR pasted_at IS NOT NULL)
) STRICT;
CREATE INDEX requests_of_member ON requests (member_id, state);

-- Agents of another tab that were asked in a thread and so may read it.
CREATE TABLE thread_guests (
  thread_id INTEGER NOT NULL REFERENCES threads ON DELETE CASCADE,
  member_id INTEGER NOT NULL REFERENCES members ON DELETE CASCADE,
  PRIMARY KEY (thread_id, member_id)
) STRICT, WITHOUT ROWID;

CREATE TABLE wakeups (
  member_id INTEGER NOT NULL REFERENCES members ON DELETE CASCADE,
  at        INTEGER NOT NULL
) STRICT;
CREATE INDEX wakeups_of_member ON wakeups (member_id, at);

CREATE TABLE hub_runs (
  id           TEXT PRIMARY KEY CHECK (id <> '' AND id NOT GLOB '*[^A-Za-z0-9_-]*'), -- names files
  tab_id       INTEGER NOT NULL REFERENCES tabs,
  member_id    INTEGER REFERENCES members, -- its name in the conversation
  opener_id    INTEGER REFERENCES members,
  opener_block TEXT NOT NULL DEFAULT '',   -- an opener that is no agent has only this
  agent        TEXT NOT NULL,
  mode         TEXT NOT NULL CHECK (mode IN ('oneshot', 'interactive', 'partner')),
  task         TEXT NOT NULL DEFAULT '',
  model        TEXT NOT NULL DEFAULT '',
  args         TEXT NOT NULL DEFAULT '',
  folder       TEXT NOT NULL,
  resume_argv  TEXT CHECK (json_valid(resume_argv)), -- a list
  block_id     TEXT NOT NULL DEFAULT '',   -- empty until its pane is open
  dock_side    TEXT CHECK (dock_side IN ('left', 'right', 'top', 'bottom')), -- NULL in a float
  dock_share   INTEGER CHECK (dock_share BETWEEN 1 AND 99), -- in percent
  instance_id  TEXT NOT NULL,    -- of the Rex Server that has or had its pane
  rex_seen_at  INTEGER NOT NULL, -- when the daemon last saw that server
  started_at   INTEGER NOT NULL,
  status       TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'failed', 'timeout', 'stopped')),
  stopped_by   TEXT CHECK (stopped_by IN ('hub', 'user', 'rex')), -- hub stop, a closed pane, or Rex's end
  ended_at     INTEGER,
  exit_code    INTEGER,
  error        TEXT NOT NULL DEFAULT '', -- why it couldn't be opened
  CHECK (mode <> 'oneshot' OR member_id IS NULL),
  CHECK ((dock_side IS NULL) = (dock_share IS NULL)),
  CHECK ((status = 'running') = (ended_at IS NULL)),
  CHECK (stopped_by IS NULL OR status = 'stopped')
) STRICT;
