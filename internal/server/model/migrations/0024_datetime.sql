ALTER TABLE owners RENAME TO owners_ms;
ALTER TABLE machines RENAME TO machines_ms;
ALTER TABLE agents RENAME TO agents_ms;
ALTER TABLE client_tokens RENAME TO client_tokens_ms;
ALTER TABLE chats RENAME TO chats_ms;
ALTER TABLE projects RENAME TO projects_ms;
ALTER TABLE sessions RENAME TO sessions_ms;
ALTER TABLE inputs RENAME TO inputs_ms;
ALTER TABLE messages RENAME TO messages_ms;
ALTER TABLE tasks RENAME TO tasks_ms;
ALTER TABLE saved_workflows RENAME TO saved_workflows_ms;
ALTER TABLE workflows RENAME TO workflows_ms;
ALTER TABLE workflow_steps RENAME TO workflow_steps_ms;

CREATE TABLE owners (
  id         TEXT PRIMARY KEY,
  super_seq  INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL
);

INSERT INTO owners
SELECT
    id, super_seq,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END
FROM owners_ms;

CREATE TABLE machines (
  id         TEXT PRIMARY KEY,
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  name       TEXT NOT NULL,
  state      TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  pair_code  TEXT NOT NULL DEFAULT '',
  pair_until DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  last_seen  DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  online     INTEGER NOT NULL DEFAULT 0,
  runtimes   TEXT NOT NULL DEFAULT '[]'
);

INSERT INTO machines
SELECT
    id, owner_id, name, state, token_hash, pair_code,
    CASE WHEN pair_until = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', pair_until / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    CASE WHEN last_seen = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', last_seen / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    online, runtimes
FROM machines_ms;

CREATE TABLE agents (
  id             TEXT PRIMARY KEY,
  machine_id     TEXT NOT NULL REFERENCES machines(id),
  name           TEXT NOT NULL,
  runtime        TEXT NOT NULL,
  role           TEXT NOT NULL DEFAULT '',
  model          TEXT NOT NULL DEFAULT '',
  description    TEXT NOT NULL DEFAULT '',
  options        TEXT NOT NULL DEFAULT '{}',
  deleted        INTEGER NOT NULL DEFAULT 0,
  created_at     DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  instructions   TEXT NOT NULL DEFAULT '',
  max_concurrent INTEGER NOT NULL DEFAULT 1,
  effort         TEXT NOT NULL DEFAULT '',
  UNIQUE (machine_id, name)
);

INSERT INTO agents
SELECT
    id, machine_id, name, runtime, role, model, description, options, deleted,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    instructions, max_concurrent, effort
FROM agents_ms;

CREATE TABLE client_tokens (
  id         TEXT PRIMARY KEY,
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  name       TEXT NOT NULL,
  hash       TEXT NOT NULL UNIQUE,
  created_at DATETIME NOT NULL,
  last_used  DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  revoked    INTEGER NOT NULL DEFAULT 0
);

INSERT INTO client_tokens
SELECT
    id, owner_id, name, hash,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    CASE WHEN last_used = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', last_used / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    revoked
FROM client_tokens_ms;

CREATE TABLE chats (
  id         TEXT PRIMARY KEY,
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  session_id TEXT NOT NULL DEFAULT '',
  title      TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL
);

INSERT INTO chats
SELECT
    id, owner_id, session_id, title,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    CASE WHEN updated_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', updated_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END
FROM chats_ms;

CREATE TABLE projects (
  id          TEXT PRIMARY KEY,
  owner_id    TEXT NOT NULL REFERENCES owners(id),
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  kind        TEXT NOT NULL,
  machine_id  TEXT NOT NULL DEFAULT '',
  path        TEXT NOT NULL DEFAULT '',
  deleted     INTEGER NOT NULL DEFAULT 0,
  created_at  DATETIME NOT NULL
);

INSERT INTO projects
SELECT
    id, owner_id, name, description, kind, machine_id, path, deleted,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END
FROM projects_ms;

CREATE TABLE sessions (
  id         TEXT PRIMARY KEY,
  agent_id   TEXT NOT NULL REFERENCES agents(id),
  task_id    TEXT NOT NULL DEFAULT '',
  state      TEXT NOT NULL,
  ref        TEXT NOT NULL DEFAULT '',
  live       INTEGER NOT NULL DEFAULT 0,
  last_seq   INTEGER NOT NULL DEFAULT 0,
  updated_at DATETIME NOT NULL
);

INSERT INTO sessions
SELECT
    id, agent_id, task_id, state, ref, live, last_seq,
    CASE WHEN updated_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', updated_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END
FROM sessions_ms;

CREATE TABLE inputs (
  id         TEXT PRIMARY KEY,
  session_id TEXT NOT NULL,
  text       TEXT NOT NULL,
  sent       INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL,
  mode       TEXT NOT NULL DEFAULT 'follow_up',
  batch      TEXT NOT NULL DEFAULT '',
  system     INTEGER NOT NULL DEFAULT 0,
  author     TEXT NOT NULL DEFAULT '',
  consumed   INTEGER NOT NULL DEFAULT 0,
  message_id TEXT NOT NULL DEFAULT ''
);

INSERT INTO inputs (rowid, id, session_id, text, sent, created_at, mode, batch, system, author, consumed, message_id)
SELECT
    rowid, id, session_id, text, sent,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    mode, batch, system, author, consumed, message_id
FROM inputs_ms;

CREATE TABLE messages (
  id          TEXT PRIMARY KEY,
  owner_id    TEXT NOT NULL,
  seq         INTEGER NOT NULL,
  author_kind TEXT NOT NULL,
  author_id   TEXT NOT NULL DEFAULT '',
  kind        TEXT NOT NULL,
  text        TEXT NOT NULL,
  created_at  DATETIME NOT NULL,
  chat_id     TEXT NOT NULL DEFAULT '',
  payload     TEXT NOT NULL DEFAULT '',
  UNIQUE (owner_id, seq)
);

INSERT INTO messages
SELECT
    id, owner_id, seq, author_kind, author_id, kind, text,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    chat_id, payload
FROM messages_ms;

CREATE TABLE tasks (
  id           TEXT PRIMARY KEY,
  owner_id     TEXT NOT NULL REFERENCES owners(id),
  agent_id     TEXT NOT NULL REFERENCES agents(id),
  session_id   TEXT NOT NULL,
  requested_by TEXT NOT NULL DEFAULT '',
  title        TEXT NOT NULL DEFAULT '',
  prompt       TEXT NOT NULL,
  state        TEXT NOT NULL,
  result       TEXT NOT NULL DEFAULT '',
  error        TEXT NOT NULL DEFAULT '',
  created_at   DATETIME NOT NULL,
  updated_at   DATETIME NOT NULL,
  turn_by      TEXT NOT NULL DEFAULT '',
  workflow_id  TEXT NOT NULL DEFAULT '',
  project_id   TEXT NOT NULL DEFAULT '',
  chat_id      TEXT NOT NULL DEFAULT '',
  number       INTEGER NOT NULL DEFAULT 0
);

INSERT INTO tasks
SELECT
    id, owner_id, agent_id, session_id, requested_by, title, prompt, state, result, error,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    CASE WHEN updated_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', updated_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    turn_by, workflow_id, project_id, chat_id, number
FROM tasks_ms;

CREATE TABLE saved_workflows (
  owner_id    TEXT NOT NULL REFERENCES owners(id),
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  meta_json   TEXT NOT NULL DEFAULT '{}',
  source      TEXT NOT NULL,
  created_at  DATETIME NOT NULL,
  updated_at  DATETIME NOT NULL,
  PRIMARY KEY (owner_id, name)
) WITHOUT ROWID;

INSERT INTO saved_workflows
SELECT
    owner_id, name, description, meta_json, source,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    CASE WHEN updated_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', updated_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END
FROM saved_workflows_ms;

CREATE TABLE workflows (
  id           TEXT PRIMARY KEY,
  owner_id     TEXT NOT NULL REFERENCES owners(id),
  requested_by TEXT NOT NULL,
  name         TEXT NOT NULL DEFAULT '',
  title        TEXT NOT NULL DEFAULT '',
  source       TEXT NOT NULL,
  args_json    TEXT NOT NULL DEFAULT 'null',
  resume_from  TEXT NOT NULL DEFAULT '',
  state        TEXT NOT NULL,
  result       TEXT NOT NULL DEFAULT '',
  error        TEXT NOT NULL DEFAULT '',
  logs         TEXT NOT NULL DEFAULT '',
  log_seq      INTEGER NOT NULL DEFAULT 0,
  created_at   DATETIME NOT NULL,
  updated_at   DATETIME NOT NULL,
  meta_json    TEXT NOT NULL DEFAULT '{}',
  chat_id      TEXT NOT NULL DEFAULT ''
);

INSERT INTO workflows
SELECT
    id, owner_id, requested_by, name, title, source, args_json, resume_from, state,
    result, error, logs, log_seq,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    CASE WHEN updated_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', updated_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    meta_json, chat_id
FROM workflows_ms;

CREATE TABLE workflow_steps (
  workflow_id TEXT NOT NULL REFERENCES workflows(id),
  step_key    TEXT NOT NULL,
  seq         INTEGER NOT NULL,
  kind        TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  target_id   TEXT NOT NULL DEFAULT '',
  phase       TEXT NOT NULL DEFAULT '',
  label       TEXT NOT NULL DEFAULT '',
  state       TEXT NOT NULL,
  output_json TEXT NOT NULL DEFAULT '',
  created_at  DATETIME NOT NULL,
  updated_at  DATETIME NOT NULL,
  loop        TEXT NOT NULL DEFAULT '',
  round       INTEGER NOT NULL DEFAULT 0,
  max_rounds  INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (workflow_id, step_key)
) WITHOUT ROWID;

INSERT INTO workflow_steps
SELECT
    workflow_id, step_key, seq, kind, fingerprint, target_id, phase, label, state,
    output_json,
    CASE WHEN created_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', created_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    CASE WHEN updated_at = 0 THEN '0001-01-01 00:00:00+00:00'
         ELSE rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', updated_at / 1000.0, 'unixepoch'), '0'), '.') || '+00:00'
    END,
    loop, round, max_rounds
FROM workflow_steps_ms;

DROP TABLE workflow_steps_ms;
DROP TABLE workflows_ms;
DROP TABLE saved_workflows_ms;
DROP TABLE tasks_ms;
DROP TABLE messages_ms;
DROP TABLE inputs_ms;
DROP TABLE sessions_ms;
DROP TABLE projects_ms;
DROP TABLE chats_ms;
DROP TABLE client_tokens_ms;
DROP TABLE agents_ms;
DROP TABLE machines_ms;
DROP TABLE owners_ms;

CREATE UNIQUE INDEX agents_live_name ON agents(name) WHERE deleted = 0;

CREATE INDEX idx_chats_owner_updated ON chats(owner_id, updated_at DESC, id DESC);

CREATE UNIQUE INDEX idx_chats_session ON chats(session_id) WHERE session_id != '';

CREATE INDEX idx_messages_owner_chat_seq ON messages(owner_id, chat_id, seq);

CREATE INDEX idx_sessions_agent ON sessions(agent_id);

CREATE UNIQUE INDEX idx_sessions_agent_task ON sessions(agent_id, task_id) WHERE task_id != '';

CREATE UNIQUE INDEX idx_tasks_owner_number ON tasks(owner_id, number) WHERE number > 0;

CREATE INDEX inputs_active ON inputs(session_id) WHERE consumed = 0;

CREATE INDEX inputs_pending ON inputs(session_id, created_at) WHERE sent = 0;

CREATE INDEX inputs_unconsumed ON inputs(session_id, created_at) WHERE consumed = 0 AND system = 0 AND mode != 'note';

CREATE INDEX inputs_waking ON inputs(session_id) WHERE sent = 0 AND mode != 'note';

CREATE UNIQUE INDEX machines_pair_code ON machines(pair_code) WHERE pair_code <> '';

CREATE UNIQUE INDEX projects_name ON projects(owner_id, name) WHERE deleted = 0;

CREATE INDEX tasks_owner ON tasks(owner_id, created_at);

CREATE INDEX workflows_active ON workflows(state) WHERE state IN ('running', 'waiting');

CREATE INDEX workflows_owner ON workflows(owner_id, created_at);
