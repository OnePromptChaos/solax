ALTER TABLE agents ADD COLUMN description TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN options     TEXT NOT NULL DEFAULT '{}';
ALTER TABLE agents ADD COLUMN deleted     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE agents ADD COLUMN created_at  INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX agents_live_name ON agents(name) WHERE deleted = 0;

ALTER TABLE machines ADD COLUMN drivers TEXT NOT NULL DEFAULT '[]';

ALTER TABLE sessions ADD COLUMN live INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN last_seq INTEGER NOT NULL DEFAULT 0;

CREATE TABLE jobs (
  id            TEXT PRIMARY KEY,
  owner_id      TEXT NOT NULL REFERENCES owners(id),
  agent_id      TEXT NOT NULL REFERENCES agents(id),
  session_id    TEXT NOT NULL,
  requested_by  TEXT NOT NULL DEFAULT '',
  title         TEXT NOT NULL DEFAULT '',
  prompt        TEXT NOT NULL,
  state         TEXT NOT NULL,
  result        TEXT NOT NULL DEFAULT '',
  error         TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX jobs_owner ON jobs(owner_id, created_at);

CREATE TABLE inputs (
  id          TEXT PRIMARY KEY,
  session_id  TEXT NOT NULL,
  text        TEXT NOT NULL,
  sent        INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL
);
CREATE INDEX inputs_pending ON inputs(session_id, created_at) WHERE sent = 0;

CREATE TABLE session_events (
  session_id  TEXT NOT NULL,
  seq         INTEGER NOT NULL,
  type        TEXT NOT NULL,
  payload     TEXT NOT NULL,
  PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;
