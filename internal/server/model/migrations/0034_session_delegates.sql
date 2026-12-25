ALTER TABLE sessions ADD COLUMN token_epoch INTEGER NOT NULL DEFAULT 0 CHECK (token_epoch >= 0);

ALTER TABLE acp_drafts RENAME TO old_acp_drafts;
CREATE TABLE acp_drafts (
  owner_id         TEXT NOT NULL REFERENCES owners(id),
  session_id       TEXT NOT NULL,
  kind             TEXT NOT NULL CHECK (kind IN ('task', 'workflow')),
  object_id        TEXT NOT NULL,
  agent_id         TEXT NOT NULL DEFAULT '',
  project_id       TEXT NOT NULL DEFAULT '',
  workflow_name    TEXT NOT NULL DEFAULT '',
  source           TEXT NOT NULL DEFAULT '',
  resume_from      TEXT NOT NULL DEFAULT '',
  args_json        TEXT NOT NULL DEFAULT '',
  created_at       DATETIME NOT NULL,
  actor_kind       TEXT NOT NULL DEFAULT 'human' CHECK (actor_kind IN ('human', 'super', 'delegate')),
  actor_session_id TEXT NOT NULL DEFAULT '',
  model            TEXT NOT NULL DEFAULT '',
  effort           TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (owner_id, session_id),
  CHECK (session_id = kind || '/' || object_id)
) WITHOUT ROWID;
INSERT INTO acp_drafts
SELECT owner_id, session_id, kind, object_id, agent_id, project_id, workflow_name,
       source, resume_from, args_json, created_at, actor_kind, actor_session_id, model, effort
FROM old_acp_drafts;
DROP TABLE old_acp_drafts;

CREATE INDEX tasks_parent ON tasks(owner_id, parent_session_id, created_at DESC, id DESC)
WHERE parent_session_id <> '' AND requested_by IN ('super', 'delegate') AND workflow_id = '';
CREATE INDEX workflows_parent ON workflows(owner_id, parent_session_id, created_at DESC, id DESC)
WHERE parent_session_id <> '' AND requested_by IN ('super', 'delegate');
CREATE INDEX workflows_parent_name ON workflows(owner_id, parent_session_id, name, created_at DESC, id DESC)
WHERE parent_session_id <> '' AND requested_by IN ('super', 'delegate');
