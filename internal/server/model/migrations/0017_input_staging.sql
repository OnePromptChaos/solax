ALTER TABLE inputs ADD COLUMN author TEXT NOT NULL DEFAULT '';
ALTER TABLE inputs ADD COLUMN consumed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE inputs ADD COLUMN message_id TEXT NOT NULL DEFAULT '';
UPDATE inputs SET consumed = 1 WHERE sent = 1;
CREATE INDEX inputs_unconsumed ON inputs(session_id, created_at) WHERE consumed = 0 AND system = 0 AND mode != 'note';
