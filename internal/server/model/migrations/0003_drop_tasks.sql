DROP TABLE members;
DROP TABLE tasks;
DROP TABLE workspaces;
DROP TABLE task_events;
DROP TABLE cursors;
DROP TABLE effects;

CREATE TABLE messages_v3 (
  id           TEXT PRIMARY KEY,
  owner_id     TEXT NOT NULL,
  seq          INTEGER NOT NULL,
  author_kind  TEXT NOT NULL,
  author_id    TEXT NOT NULL DEFAULT '',
  kind         TEXT NOT NULL,
  text         TEXT NOT NULL,
  created_at   INTEGER NOT NULL,
  UNIQUE (owner_id, seq)
);
INSERT INTO messages_v3 (id, owner_id, seq, author_kind, author_id, kind, text, created_at)
  SELECT id, owner_id, seq, author_kind, author_id, kind, text, created_at
  FROM messages WHERE workspace_id = '';
DROP TABLE messages;
ALTER TABLE messages_v3 RENAME TO messages;

ALTER TABLE sessions RENAME COLUMN task_id TO job_id;
