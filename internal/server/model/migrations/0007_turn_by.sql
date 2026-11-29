ALTER TABLE tasks ADD COLUMN turn_by TEXT NOT NULL DEFAULT '';
UPDATE tasks SET turn_by = requested_by;

ALTER TABLE inputs ADD COLUMN mode TEXT NOT NULL DEFAULT 'follow_up';
CREATE INDEX inputs_waking ON inputs(session_id) WHERE sent = 0 AND mode != 'note';
