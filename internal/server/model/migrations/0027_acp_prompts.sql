CREATE TABLE acp_drafts (
  owner_id      TEXT NOT NULL REFERENCES owners(id),
  session_id    TEXT NOT NULL,
  kind          TEXT NOT NULL CHECK (kind IN ('task', 'workflow')),
  object_id     TEXT NOT NULL,
  agent_id      TEXT NOT NULL DEFAULT '',
  project_id    TEXT NOT NULL DEFAULT '',
  workflow_name TEXT NOT NULL DEFAULT '',
  source        TEXT NOT NULL DEFAULT '',
  resume_from   TEXT NOT NULL DEFAULT '',
  args_json     TEXT NOT NULL DEFAULT '',
  created_at    DATETIME NOT NULL,
  PRIMARY KEY (owner_id, session_id),
  CHECK (session_id = kind || '/' || object_id)
) WITHOUT ROWID;

CREATE TABLE acp_prompts (
  owner_id        TEXT NOT NULL REFERENCES owners(id),
  session_id      TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  digest          TEXT NOT NULL,
  message_id      TEXT NOT NULL,
  text            TEXT NOT NULL,
  target_id       TEXT NOT NULL DEFAULT '',
  created_at      DATETIME NOT NULL,
  PRIMARY KEY (owner_id, session_id, idempotency_key),
  UNIQUE (owner_id, session_id, message_id)
) WITHOUT ROWID;
