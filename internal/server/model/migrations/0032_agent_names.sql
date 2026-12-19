PRAGMA defer_foreign_keys = ON;

CREATE TEMP TABLE agents_backup AS SELECT * FROM agents;
DROP TABLE agents;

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
  effort         TEXT NOT NULL DEFAULT ''
);

INSERT INTO agents
SELECT id, machine_id, name, runtime, role, model, description, options, deleted,
       created_at, instructions, max_concurrent, effort
FROM agents_backup;
DROP TABLE agents_backup;

CREATE UNIQUE INDEX agents_live_name ON agents(name, machine_id) WHERE deleted = 0;
