ALTER TABLE tasks ADD COLUMN parent_session_id TEXT NOT NULL DEFAULT '';
ALTER TABLE workflows ADD COLUMN parent_session_id TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN closed INTEGER NOT NULL DEFAULT 0 CHECK (closed IN (0, 1));

UPDATE tasks SET parent_session_id = 'workflow/' || workflow_id WHERE workflow_id <> '';
UPDATE tasks SET parent_session_id = 'chat/' || chat_id
WHERE requested_by = 'super' AND workflow_id = '' AND chat_id <> '';
UPDATE workflows SET parent_session_id = 'chat/' || chat_id
WHERE requested_by = 'super' AND chat_id <> '';

DROP VIEW public_sessions;

CREATE VIEW public_workflow_parents AS
SELECT w.id, w.owner_id, coalesce('chat/' || c.id, 'task/' || r.id, '') AS parent_id,
       (w.requested_by IN ('super', 'delegate') OR w.parent_session_id <> '')
         AND c.id IS NULL AND r.id IS NULL AS read_only
FROM workflows w
LEFT JOIN chats c ON w.requested_by IN ('super', 'delegate') AND c.owner_id = w.owner_id
  AND c.id = CASE WHEN w.parent_session_id = '' THEN nullif(w.chat_id, '')
                  WHEN w.parent_session_id GLOB 'chat/*' THEN substr(w.parent_session_id, 6) END
LEFT JOIN tasks r ON w.requested_by IN ('super', 'delegate') AND r.owner_id = w.owner_id
  AND w.parent_session_id GLOB 'task/*' AND r.id = substr(w.parent_session_id, 6)
  AND r.requested_by = 'human' AND r.workflow_id = '' AND r.parent_session_id = '';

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
       link.parent_id, coalesce(nullif(link.parent_id, ''), 'workflow/' || w.id), '',
       link.read_only,
       coalesce(nullif(w.title, ''), w.name), w.state, w.error, w.created_at, w.updated_at, '', '/',
       0, 0, 0, 0, 0
FROM workflows w JOIN public_workflow_parents link ON link.id = w.id
UNION ALL
SELECT 'task/' || t.id, t.owner_id, 'task', t.id,
       coalesce('workflow/' || w.id, 'chat/' || c.id, 'task/' || r.id, ''),
       coalesce(nullif(w.parent_id, ''), 'workflow/' || w.id, 'chat/' || c.id, 'task/' || r.id, 'task/' || t.id),
       coalesce(s.id, ''),
       CASE WHEN t.workflow_id <> '' OR t.requested_by = 'workflow'
            THEN w.id IS NULL OR w.read_only
            ELSE (t.requested_by IN ('super', 'delegate') OR t.parent_session_id <> '')
              AND c.id IS NULL AND r.id IS NULL END,
       t.title, t.state, t.error, t.created_at, t.updated_at,
       t.project_id, CASE WHEN p.path LIKE '/%' THEN p.path ELSE '/' END, t.number,
       EXISTS (SELECT 1 FROM workflow_steps step
               WHERE step.workflow_id = w.id AND step.target_id = t.id AND step.state = 'pending'),
       0, 0, 0
FROM tasks t
LEFT JOIN public_workflow_parents w ON w.id = t.workflow_id AND w.owner_id = t.owner_id
LEFT JOIN chats c ON t.workflow_id = '' AND t.requested_by IN ('super', 'delegate') AND c.owner_id = t.owner_id
  AND c.id = CASE WHEN t.parent_session_id = '' THEN nullif(t.chat_id, '')
                  WHEN t.parent_session_id GLOB 'chat/*' THEN substr(t.parent_session_id, 6) END
LEFT JOIN tasks r ON t.workflow_id = '' AND t.requested_by IN ('super', 'delegate') AND r.owner_id = t.owner_id
  AND t.parent_session_id GLOB 'task/*' AND r.id = substr(t.parent_session_id, 6)
  AND r.requested_by = 'human' AND r.workflow_id = '' AND r.parent_session_id = ''
LEFT JOIN projects p ON p.id = t.project_id AND p.owner_id = t.owner_id
LEFT JOIN sessions s ON s.id = t.session_id AND s.task_id = t.id AND s.agent_id = t.agent_id
  AND EXISTS (SELECT 1 FROM agents a JOIN machines m ON m.id = a.machine_id
              WHERE a.id = s.agent_id AND m.owner_id = t.owner_id);

DROP TRIGGER record_prompt;
DROP VIEW public_prompt_events;
CREATE VIEW public_prompt_events AS
SELECT p.owner_id, p.session_id AS source_session_id, coalesce(nullif(p.target_id, ''), p.session_id) AS session_id,
       'prompt/' || p.message_id AS source_key, p.message_id,
       json_object(
         'sessionId', coalesce(nullif(p.target_id, ''), p.session_id),
         'update', json_object(
           'sessionUpdate', 'user_message', 'messageId', p.message_id,
           'content', CASE WHEN p.content_json <> '' THEN json(p.content_json)
                           ELSE json_array(json_object('type', 'text', 'text', p.text)) END),
         '_meta', json_object('solax.dev/event', json_object('at', replace(p.created_at, ' ', 'T')))
       ) AS payload
FROM acp_prompts p
WHERE (p.target_id = '' AND p.session_id NOT GLOB 'chat/*')
   OR (p.target_id <> '' AND EXISTS (
     SELECT 1 FROM public_sessions child
     WHERE child.owner_id = p.owner_id AND child.id = p.target_id AND child.kind = 'task'
       AND child.parent_id = p.session_id AND child.root_id = p.session_id AND NOT child.read_only
   ));

CREATE TRIGGER record_prompt AFTER INSERT ON acp_prompts
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_prompt_events
  WHERE owner_id = NEW.owner_id AND source_session_id = NEW.session_id AND message_id = NEW.message_id;
END;

CREATE INDEX acp_prompt_destination ON acp_prompts(
  owner_id, coalesce(nullif(target_id, ''), session_id), message_id
);

DROP VIEW public_runtime_events;
CREATE VIEW public_runtime_events AS
SELECT m.owner_id, coalesce('task/' || t.id, 'chat/' || c.id) AS session_id,
       'runtime/' || e.session_id || '/' || e.seq AS source_key,
       e.session_id AS runtime_id, e.seq AS source_seq,
       CASE WHEN i.system = 1 THEN 1
            WHEN (human.id IS NOT NULL OR p.target_id <> '') AND json_type(e.payload, '$.update.content') IS NOT 'null'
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
  AND coalesce(nullif(p.target_id, ''), p.session_id) = 'task/' || t.id
  AND p.message_id = json_extract(e.payload, '$.update.messageId')
LEFT JOIN inputs i ON e.type = 'user_message' AND i.session_id = s.id AND i.id = json_extract(e.payload, '$.update.messageId')
LEFT JOIN messages human ON e.type = 'user_message' AND human.author_kind = 'human'
  AND human.id = coalesce(nullif(i.message_id, ''), json_extract(e.payload, '$.update.messageId'))
  AND human.chat_id = c.id AND human.owner_id = c.owner_id
WHERE (t.id IS NOT NULL OR c.id IS NOT NULL)
  AND e.type NOT IN ('subagent_update', 'session_message', 'session_info_update', 'replay_complete')
  AND e.type NOT GLOB '*_chunk';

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
  AND t.owner_id = m.owner_id AND t.requested_by IN ('super', 'delegate') AND t.workflow_id = ''
  AND coalesce(nullif(t.parent_session_id, ''), 'chat/' || t.chat_id) = 'chat/' || c.id
LEFT JOIN workflows w ON json_extract(nullif(m.payload, ''), '$.senderSessionId') GLOB 'workflow/*'
  AND w.id = substr(json_extract(nullif(m.payload, ''), '$.senderSessionId'), 10)
  AND w.owner_id = m.owner_id AND w.requested_by IN ('super', 'delegate')
  AND coalesce(nullif(w.parent_session_id, ''), 'chat/' || w.chat_id) = 'chat/' || c.id;

CREATE TEMP TABLE child_prompts AS
SELECT p.owner_id, p.session_id, p.source_key, p.message_id, p.payload
FROM public_prompt_events p
JOIN tasks t ON t.id = substr(p.session_id, 6) AND t.owner_id = p.owner_id
JOIN inputs i ON i.id = p.message_id AND i.session_id = t.session_id AND i.system = 0
WHERE p.source_session_id GLOB 'chat/*' AND p.session_id GLOB 'task/*';

UPDATE public_events AS e SET source_key = p.source_key,
  payload = json_set(e.payload, '$.update.content', json_extract(p.payload, '$.update.content'))
FROM child_prompts p
WHERE e.owner_id = p.owner_id AND e.session_id = p.session_id
  AND e.seq = (
    SELECT min(seq) FROM public_events
    WHERE owner_id = p.owner_id AND session_id = p.session_id AND source_key GLOB 'runtime/*'
      AND json_extract(payload, '$.update.sessionUpdate') = 'user_message'
      AND json_extract(payload, '$.update.messageId') = p.message_id
      AND json_type(payload, '$.update.content') = 'array'
  ) AND NOT EXISTS (
    SELECT 1 FROM public_events
    WHERE owner_id = p.owner_id AND session_id = p.session_id AND source_key = p.source_key
  );

INSERT INTO public_event_writes
SELECT owner_id, session_id, source_key, payload FROM child_prompts
ORDER BY json_extract(payload, '$._meta."solax.dev/event".at'), message_id;
DROP TABLE child_prompts;
