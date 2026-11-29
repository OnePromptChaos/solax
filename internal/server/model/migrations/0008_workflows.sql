CREATE TABLE workflows (
  id            TEXT PRIMARY KEY,
  owner_id      TEXT NOT NULL REFERENCES owners(id),
  requested_by  TEXT NOT NULL,
  name          TEXT NOT NULL DEFAULT '',
  title         TEXT NOT NULL DEFAULT '',
  source        TEXT NOT NULL,
  args_json     TEXT NOT NULL DEFAULT 'null',
  resume_from   TEXT NOT NULL DEFAULT '',
  state         TEXT NOT NULL,
  result        TEXT NOT NULL DEFAULT '',
  error         TEXT NOT NULL DEFAULT '',
  logs          TEXT NOT NULL DEFAULT '',
  log_seq       INTEGER NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX workflows_owner ON workflows(owner_id, created_at);
CREATE INDEX workflows_active ON workflows(state) WHERE state IN ('running', 'waiting');

CREATE TABLE workflow_steps (
  workflow_id   TEXT NOT NULL REFERENCES workflows(id),
  step_key      TEXT NOT NULL,
  seq           INTEGER NOT NULL,
  kind          TEXT NOT NULL,
  fingerprint   TEXT NOT NULL,
  target_id     TEXT NOT NULL DEFAULT '',
  phase         TEXT NOT NULL DEFAULT '',
  label         TEXT NOT NULL DEFAULT '',
  state         TEXT NOT NULL,
  output_json   TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  PRIMARY KEY (workflow_id, step_key)
) WITHOUT ROWID;

CREATE TABLE saved_workflows (
  owner_id      TEXT NOT NULL REFERENCES owners(id),
  name          TEXT NOT NULL,
  description   TEXT NOT NULL DEFAULT '',
  meta_json     TEXT NOT NULL DEFAULT '{}',
  source        TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  PRIMARY KEY (owner_id, name)
) WITHOUT ROWID;

ALTER TABLE tasks ADD COLUMN workflow_id TEXT NOT NULL DEFAULT '';
