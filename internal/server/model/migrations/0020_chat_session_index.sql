UPDATE chats SET session_id = ''
WHERE session_id != ''
  AND rowid NOT IN (SELECT MIN(rowid) FROM chats WHERE session_id != '' GROUP BY session_id);

DROP INDEX idx_chats_session;
CREATE UNIQUE INDEX idx_chats_session ON chats(session_id) WHERE session_id != '';

CREATE INDEX idx_sessions_agent ON sessions(agent_id);
CREATE INDEX inputs_active ON inputs(session_id) WHERE consumed = 0;
