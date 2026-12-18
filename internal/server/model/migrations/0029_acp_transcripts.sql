ALTER TABLE acp_drafts ADD COLUMN actor_kind TEXT NOT NULL DEFAULT 'human'
  CHECK (actor_kind IN ('human', 'super'));
ALTER TABLE acp_drafts ADD COLUMN actor_session_id TEXT NOT NULL DEFAULT '';

CREATE VIEW public_chats AS
SELECT c.id, c.owner_id, c.title, c.created_at, c.updated_at,
       CAST(coalesce(s.id, '') AS TEXT) AS runtime_id,
       CAST(CASE WHEN s.live AND (s.state = 'busy' OR EXISTS (
         SELECT 1 FROM inputs i WHERE i.session_id = s.id
           AND i.consumed = 0 AND i.sent = 1 AND i.mode <> 'note'
       )) THEN 1 ELSE 0 END AS INTEGER) AS busy,
       CAST(EXISTS (
         SELECT 1 FROM inputs i WHERE i.session_id = s.id
           AND i.consumed = 0 AND i.sent = 0 AND i.mode <> 'note'
       ) AS INTEGER) AS queued
FROM chats c LEFT JOIN sessions s ON s.id = c.session_id AND s.task_id = ''
  AND EXISTS (SELECT 1 FROM agents a JOIN machines m ON m.id = a.machine_id
              WHERE a.id = s.agent_id AND m.owner_id = c.owner_id);

DROP VIEW public_sessions;
CREATE VIEW public_sessions AS
SELECT CAST('chat/' || c.id AS TEXT) AS id, c.owner_id, 'chat' AS kind, c.id AS business_id,
       '' AS parent_id, CAST('chat/' || c.id AS TEXT) AS root_id, c.runtime_id,
       0 AS read_only, c.title,
       CAST(CASE WHEN c.busy OR c.queued THEN 'running' ELSE 'idle' END AS TEXT) AS state,
       '' AS error, c.created_at, c.updated_at, '' AS project_id, '/' AS cwd,
       0 AS number, 0 AS awaited,
       CAST(c.id = (SELECT d.id FROM chats d WHERE d.owner_id = c.owner_id
                    ORDER BY d.created_at, d.id LIMIT 1) AS INTEGER) AS is_default,
       c.busy, c.queued
FROM public_chats c
UNION ALL
SELECT 'workflow/' || w.id, w.owner_id, 'workflow', w.id,
       coalesce('chat/' || c.id, ''), coalesce('chat/' || c.id, 'workflow/' || w.id), '',
       w.requested_by = 'super' AND c.id IS NULL,
       coalesce(nullif(w.title, ''), w.name), w.state, w.error, w.created_at, w.updated_at, '', '/',
       0, 0, 0, 0, 0
FROM workflows w LEFT JOIN chats c ON w.requested_by = 'super' AND c.owner_id = w.owner_id AND c.id = w.chat_id
UNION ALL
SELECT 'task/' || t.id, t.owner_id, 'task', t.id,
       coalesce('workflow/' || w.id, 'chat/' || c.id, ''),
       coalesce('chat/' || c.id, 'workflow/' || w.id, 'task/' || t.id),
       coalesce(s.id, ''),
       CASE WHEN t.workflow_id <> '' OR t.requested_by = 'workflow'
            THEN w.id IS NULL OR (w.requested_by = 'super' AND c.id IS NULL)
            ELSE t.requested_by = 'super' AND c.id IS NULL END,
       t.title, t.state, t.error, t.created_at, t.updated_at,
       t.project_id, CASE WHEN p.path LIKE '/%' THEN p.path ELSE '/' END, t.number,
       EXISTS (SELECT 1 FROM workflow_steps step
               WHERE step.workflow_id = w.id AND step.target_id = t.id AND step.state = 'pending'),
       0, 0, 0
FROM tasks t
LEFT JOIN workflows w ON w.id = t.workflow_id AND w.owner_id = t.owner_id
LEFT JOIN chats c ON c.owner_id = t.owner_id AND c.id =
  CASE WHEN t.workflow_id <> '' AND w.requested_by = 'super' THEN w.chat_id
       WHEN t.workflow_id = '' AND t.requested_by = 'super' THEN t.chat_id END
LEFT JOIN projects p ON p.id = t.project_id AND p.owner_id = t.owner_id
LEFT JOIN sessions s ON s.id = t.session_id AND s.task_id = t.id AND s.agent_id = t.agent_id
  AND EXISTS (SELECT 1 FROM agents a JOIN machines m ON m.id = a.machine_id
              WHERE a.id = s.agent_id AND m.owner_id = t.owner_id);

CREATE TABLE public_sequences (
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  session_id TEXT NOT NULL,
  high       INTEGER NOT NULL CHECK (high > 0),
  PRIMARY KEY (owner_id, session_id)
) WITHOUT ROWID;

INSERT INTO public_sequences
SELECT owner_id, session_id, max(seq) FROM public_events GROUP BY owner_id, session_id;

DROP TRIGGER append_public_event;
CREATE TRIGGER append_public_event INSTEAD OF INSERT ON public_event_writes
WHEN NOT EXISTS (
  SELECT 1 FROM public_events WHERE owner_id = NEW.owner_id
    AND session_id = NEW.session_id AND source_key = NEW.source_key
)
BEGIN
  INSERT INTO public_sequences(owner_id, session_id, high)
  VALUES (NEW.owner_id, NEW.session_id, 1)
  ON CONFLICT (owner_id, session_id) DO UPDATE SET high = high + 1;

  INSERT INTO public_events(owner_id, session_id, seq, source_key, payload)
  SELECT owner_id, session_id, high, NEW.source_key, NEW.payload
  FROM public_sequences WHERE owner_id = NEW.owner_id AND session_id = NEW.session_id;
END;

CREATE TEMP TABLE child_reports AS
WITH children AS (
  SELECT id, owner_id, seq, sender, chat_session, payload, text,
         CASE json_extract(payload, '$.state.stopReason')
           WHEN 'end_turn' THEN 'done'
           WHEN 'error' THEN 'failed'
           WHEN 'cancelled' THEN 'cancelled'
           ELSE CASE json_extract(payload, '$.state.state') WHEN 'requires_action' THEN 'waiting' ELSE 'running' END
         END AS state
  FROM public_chat_messages
  WHERE sender IS NOT NULL AND json_extract(nullif(payload, ''), '$.sessionUpdate') = 'subagent_update'
), reports AS (
  SELECT *, row_number() OVER (PARTITION BY owner_id, sender ORDER BY seq DESC) AS latest,
         row_number() OVER (PARTITION BY owner_id, sender, state ORDER BY seq) AS ordinal,
         count(*) OVER (PARTITION BY owner_id, sender, state) AS total
  FROM children
), answers AS (
  SELECT owner_id, session_id, json_extract(payload, '$.update._meta."solax.dev/answer"') AS answer,
         row_number() OVER (PARTITION BY owner_id, session_id ORDER BY seq) AS ordinal,
         count(*) OVER (PARTITION BY owner_id, session_id) AS total
  FROM public_events
  WHERE session_id GLOB 'task/*' AND json_extract(payload, '$.update.sessionUpdate') = 'state_update'
    AND json_extract(payload, '$.update.stopReason') = 'end_turn'
)
SELECT r.id, r.owner_id, r.chat_session, r.sender, r.state,
       json_set(json_extract(r.payload, '$._meta."solax.dev/child"'), '$.state', r.state) AS child,
       coalesce(
         CASE r.state
           WHEN 'waiting' THEN nullif(json_extract(r.payload, '$._meta."solax.dev/child".question'), '')
           WHEN 'failed' THEN coalesce(nullif(json_extract(r.payload, '$.state.error.message'), ''),
             nullif(w.error, ''), CASE WHEN r.latest = 1 THEN nullif(t.error, '') END)
           WHEN 'done' THEN coalesce(nullif(w.result, ''),
             CASE WHEN r.latest = 1 AND t.state = 'done' THEN nullif(t.result, '') END, nullif(a.answer, ''))
         END, r.text
       ) AS content
FROM reports r
LEFT JOIN tasks t ON r.sender GLOB 'task/*' AND t.id = substr(r.sender, 6) AND t.owner_id = r.owner_id
LEFT JOIN workflows w ON r.sender GLOB 'workflow/*' AND w.id = substr(r.sender, 10) AND w.owner_id = r.owner_id
LEFT JOIN answers a ON a.owner_id = r.owner_id AND a.session_id = r.sender
  AND r.ordinal = a.ordinal AND r.total = a.total;

UPDATE messages SET payload = json_object(
  'sessionUpdate', 'session_message', 'messageId', r.id,
  'senderSessionId', r.sender, 'recipientSessionId', r.chat_session, 'senderMessageId', 'report/' || r.id,
  'content', json_array(json_object('type', 'text', 'text', r.content)),
  '_meta', json_object('solax.dev/child', json(r.child))
)
FROM child_reports r WHERE messages.owner_id = r.owner_id AND messages.id = r.id;

DROP TRIGGER record_runtime_event;
DROP VIEW public_runtime_events;
CREATE VIEW public_runtime_events AS
SELECT m.owner_id, coalesce('task/' || t.id, 'chat/' || c.id) AS session_id,
       'runtime/' || e.session_id || '/' || e.seq AS source_key,
       e.session_id AS runtime_id, e.seq AS source_seq,
       CASE WHEN i.system = 1 THEN 1
            WHEN human.id IS NOT NULL AND json_type(e.payload, '$.update.content') IS NOT 'null'
              AND json_type(e.payload, '$.update._meta') IS NULL THEN 1
            ELSE 0 END AS hidden,
       json_object(
         'sessionId', coalesce('task/' || t.id, 'chat/' || c.id),
         'update', json(CASE WHEN p.message_id IS NOT NULL OR human.id IS NOT NULL THEN
             json_set(CASE WHEN json_type(e.payload, '$.update.content') = 'array'
               THEN json_remove(json_extract(e.payload, '$.update'), '$.content')
               ELSE json_extract(e.payload, '$.update') END,
               '$.messageId', coalesce(p.message_id, human.id))
           ELSE json_remove(json_extract(e.payload, '$.update'), '$.ref.native_id', '$.ref.path') END),
         '_meta', json_object(
           'solax.dev/event', json_extract(e.payload, '$._meta."solax.dev/event"'),
           'solax.dev/runtime', json_object('id', e.session_id, 'seq', e.seq)
         )
       ) AS payload
FROM session_events e
JOIN sessions s ON s.id = e.session_id
JOIN agents a ON a.id = s.agent_id
JOIN machines m ON m.id = a.machine_id
LEFT JOIN tasks t ON t.id = s.task_id AND t.agent_id = s.agent_id AND t.session_id = s.id AND t.owner_id = m.owner_id
LEFT JOIN chats c ON s.task_id = '' AND c.session_id = s.id AND c.owner_id = m.owner_id
LEFT JOIN acp_prompts p ON e.type = 'user_message' AND p.owner_id = t.owner_id
  AND p.session_id = 'task/' || t.id AND p.message_id = json_extract(e.payload, '$.update.messageId')
LEFT JOIN inputs i ON e.type = 'user_message' AND i.session_id = c.session_id AND i.id = json_extract(e.payload, '$.update.messageId')
LEFT JOIN messages human ON e.type = 'user_message' AND human.author_kind = 'human'
  AND human.id = coalesce(nullif(i.message_id, ''), json_extract(e.payload, '$.update.messageId'))
  AND human.chat_id = c.id AND human.owner_id = c.owner_id
WHERE (t.id IS NOT NULL OR c.id IS NOT NULL)
  AND e.type NOT IN ('subagent_update', 'session_message', 'session_info_update', 'replay_complete')
  AND e.type NOT GLOB '*_chunk';

CREATE TRIGGER record_runtime_event AFTER INSERT ON session_events
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_runtime_events
  WHERE runtime_id = NEW.session_id AND source_seq = NEW.seq AND NOT hidden;
END;

CREATE INDEX public_runtime_replies ON public_events(
  owner_id, session_id, json_extract(payload, '$.update.messageId')
) WHERE source_key GLOB 'runtime/*' AND json_extract(payload, '$.update.sessionUpdate') = 'agent_message'
  AND json_type(payload, '$.update.content') = 'array';

DROP TRIGGER record_chat_message;
DROP VIEW public_message_events;
DROP VIEW public_chat_messages;
CREATE VIEW public_chat_messages AS
SELECT m.id, m.owner_id, m.seq, 'chat/' || m.chat_id AS chat_session, m.author_kind, m.text,
       replace(m.created_at, ' ', 'T') AS at, nullif(m.payload, '') AS payload,
       json_extract(nullif(m.payload, ''), '$.sessionUpdate') AS tag,
       CASE WHEN m.author_kind = 'system'
          AND json_extract(nullif(m.payload, ''), '$.sessionUpdate') = 'session_message'
          AND json_extract(nullif(m.payload, ''), '$.recipientSessionId') = 'chat/' || m.chat_id
          AND json_extract(nullif(m.payload, ''), '$.messageId') = m.id
          AND json_extract(nullif(m.payload, ''), '$.senderMessageId') = 'report/' || m.id
          AND (t.id IS NOT NULL OR w.id IS NOT NULL)
          THEN json_extract(nullif(m.payload, ''), '$.senderSessionId') END AS sender,
       CASE WHEN m.author_kind = 'super' AND json_extract(nullif(m.payload, ''), '$.sessionUpdate') = 'agent_message'
          AND EXISTS (
            SELECT 1 FROM public_events e INDEXED BY public_runtime_replies
            WHERE e.owner_id = m.owner_id AND e.session_id = 'chat/' || m.chat_id
              AND e.source_key GLOB 'runtime/*' AND json_extract(e.payload, '$.update.sessionUpdate') = 'agent_message'
              AND json_type(e.payload, '$.update.content') = 'array'
              AND json_extract(e.payload, '$.update.messageId') = json_extract(nullif(m.payload, ''), '$.messageId')
          ) THEN 1 ELSE 0 END AS runtime_copy
FROM messages m JOIN chats c ON c.id = m.chat_id AND c.owner_id = m.owner_id
LEFT JOIN tasks t ON json_extract(nullif(m.payload, ''), '$.senderSessionId') GLOB 'task/*'
  AND t.id = substr(json_extract(nullif(m.payload, ''), '$.senderSessionId'), 6)
  AND t.owner_id = m.owner_id AND t.requested_by = 'super' AND t.chat_id = c.id AND t.workflow_id = ''
LEFT JOIN workflows w ON json_extract(nullif(m.payload, ''), '$.senderSessionId') GLOB 'workflow/*'
  AND w.id = substr(json_extract(nullif(m.payload, ''), '$.senderSessionId'), 10)
  AND w.owner_id = m.owner_id AND w.requested_by = 'super' AND w.chat_id = c.id;

CREATE VIEW public_message_events AS
SELECT m.owner_id, m.chat_session AS session_id, 'message/' || m.id AS source_key,
       m.id AS message_id, m.seq AS source_seq,
       json_object(
         'sessionId', m.chat_session,
         'update', json(CASE
           WHEN m.sender IS NOT NULL OR m.tag = 'agent_message' THEN m.payload
           WHEN m.tag = 'user_message' THEN json_set(m.payload, '$.messageId', m.id)
           ELSE json_object(
             'sessionUpdate', CASE WHEN m.author_kind = 'human' THEN 'user_message' ELSE 'agent_message' END,
             'messageId', m.id, 'content', json_array(json_object('type', 'text', 'text', m.text)))
           END),
         '_meta', json_object('solax.dev/event', json_object('at', m.at))
       ) AS payload
FROM public_chat_messages m
WHERE NOT m.runtime_copy AND (m.tag IS NOT 'session_message' OR m.sender IS NOT NULL)
UNION ALL
SELECT m.owner_id, m.sender, 'report/' || m.id, m.id, m.seq,
       json_object(
         'sessionId', m.sender,
         'update', json_set(json_remove(m.payload, '$.senderMessageId'),
                            '$.messageId', 'report/' || m.id, '$.recipientMessageId', m.id),
         '_meta', json_object('solax.dev/event', json_object('at', m.at))
       )
FROM public_chat_messages m WHERE m.sender IS NOT NULL;

CREATE TRIGGER record_chat_message AFTER INSERT ON messages
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_message_events WHERE message_id = NEW.id;
  SELECT RAISE(ABORT, 'Invalid child report')
  WHERE json_extract(nullif(NEW.payload, ''), '$.sessionUpdate') = 'session_message'
    AND NOT EXISTS (SELECT 1 FROM public_events WHERE owner_id = NEW.owner_id AND session_id = 'chat/' || NEW.chat_id
                    AND source_key = 'message/' || NEW.id);
END;

CREATE TEMP TABLE runtime_prompts AS
SELECT owner_id, session_id, source_key, payload, hidden FROM public_runtime_events
WHERE json_extract(payload, '$.update.sessionUpdate') = 'user_message';

DELETE FROM public_events
WHERE (owner_id, session_id, source_key) IN (
  SELECT owner_id, session_id, source_key FROM runtime_prompts WHERE hidden
  UNION ALL
  SELECT owner_id, chat_session, 'message/' || id FROM public_chat_messages WHERE runtime_copy
);

UPDATE public_events SET payload = p.payload
FROM runtime_prompts p
WHERE NOT p.hidden AND public_events.owner_id = p.owner_id
  AND public_events.session_id = p.session_id AND public_events.source_key = p.source_key;
DROP TABLE runtime_prompts;

UPDATE public_events SET payload = p.payload
FROM public_message_events p
WHERE public_events.owner_id = p.owner_id AND public_events.session_id = p.session_id
  AND public_events.source_key = p.source_key;

CREATE TEMP TABLE transcript_check (
  private_data INTEGER NOT NULL CHECK (private_data = 0),
  missing      INTEGER NOT NULL CHECK (missing = 0),
  invalid      INTEGER NOT NULL CHECK (invalid = 0)
);

INSERT INTO transcript_check
SELECT (SELECT count(*) FROM public_events WHERE json_type(payload, '$._meta."solax.dev/message"') IS NOT NULL),
       (SELECT count(*) FROM child_reports r
        LEFT JOIN public_events i ON i.owner_id = r.owner_id AND i.session_id = r.chat_session AND i.source_key = 'message/' || r.id
        LEFT JOIN public_events o ON o.owner_id = r.owner_id AND o.session_id = r.sender AND o.source_key = 'report/' || r.id
        WHERE i.seq IS NULL OR o.seq IS NULL),
       (SELECT count(*) FROM pragma_foreign_key_check);
DROP TABLE transcript_check;
DROP TABLE child_reports;
