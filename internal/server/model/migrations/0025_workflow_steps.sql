ALTER TABLE workflow_steps ADD COLUMN question TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_steps ADD COLUMN wake_at DATETIME;
ALTER TABLE workflow_steps ADD COLUMN schema_json TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_steps ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_steps ADD COLUMN input_id TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_steps ADD COLUMN turn_id TEXT NOT NULL DEFAULT '';

UPDATE workflow_steps SET question = target_id, target_id = '' WHERE kind = 'ask';
UPDATE workflow_steps
SET wake_at = strftime('%Y-%m-%d %H:%M:%f', CAST(target_id AS INTEGER) / 1000.0, 'unixepoch') || '+00:00',
    target_id = ''
WHERE kind = 'sleep' AND target_id <> '' AND target_id NOT GLOB '*[^0-9]*';

CREATE UNIQUE INDEX workflow_pending_turn ON workflow_steps(target_id)
WHERE state = 'pending' AND input_id <> '';
