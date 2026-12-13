CREATE INDEX chats_default ON chats(owner_id, created_at, id);
CREATE INDEX tasks_session ON tasks(session_id);
CREATE INDEX tasks_workflow ON tasks(workflow_id);
CREATE INDEX workflow_target ON workflow_steps(target_id, workflow_id, state);

UPDATE tasks SET workflow_id = link.workflow_id
FROM (
  SELECT w.owner_id, s.target_id, min(w.id) AS workflow_id
  FROM workflow_steps s JOIN workflows w ON w.id = s.workflow_id
  WHERE s.kind = 'task' AND s.target_id <> ''
  GROUP BY w.owner_id, s.target_id HAVING count(DISTINCT w.id) = 1
) AS link
WHERE tasks.owner_id = link.owner_id AND tasks.id = link.target_id
  AND tasks.requested_by = 'workflow' AND tasks.workflow_id = '';

CREATE TEMP TABLE child_chats AS
SELECT m.owner_id, json_extract(m.payload, '$._meta."solax.dev/child".kind') AS kind,
       json_extract(m.payload, '$.sessionId') AS child_id, min(c.id) AS chat_id
FROM messages m JOIN chats c ON c.owner_id = m.owner_id AND c.id = m.chat_id
WHERE m.author_kind = 'system'
  AND CASE WHEN json_valid(m.payload) THEN json_extract(m.payload, '$.sessionUpdate') END = 'subagent_update'
GROUP BY m.owner_id, 2, 3 HAVING count(DISTINCT c.id) = 1;

UPDATE workflows SET chat_id = link.chat_id FROM child_chats link
WHERE workflows.owner_id = link.owner_id AND workflows.id = link.child_id
  AND link.kind = 'workflow' AND workflows.requested_by = 'super' AND workflows.chat_id = '';

UPDATE tasks SET chat_id = link.chat_id FROM child_chats link
WHERE tasks.owner_id = link.owner_id AND tasks.id = link.child_id
  AND link.kind = 'task' AND tasks.requested_by = 'super'
  AND tasks.chat_id = '' AND tasks.workflow_id = '';

DROP TABLE child_chats;

CREATE VIEW public_sessions AS
SELECT CAST('chat/' || c.id AS TEXT) AS id, c.owner_id, 'chat' AS kind, c.id AS business_id,
       '' AS parent_id, CAST('chat/' || c.id AS TEXT) AS root_id,
       CAST(coalesce(s.id, '') AS TEXT) AS runtime_id,
       0 AS read_only, c.title,
       CAST(CASE WHEN (s.live AND s.state = 'busy') OR EXISTS (
              SELECT 1 FROM inputs i WHERE i.session_id = s.id AND i.consumed = 0
                AND i.mode <> 'note' AND (i.sent = 0 OR s.live)
            ) THEN 'running' ELSE 'idle' END AS TEXT) AS state,
       '' AS error, c.created_at, c.updated_at, '' AS project_id, '/' AS cwd,
       0 AS number, 0 AS awaited,
       CAST(c.id = (SELECT d.id FROM chats d WHERE d.owner_id = c.owner_id
                    ORDER BY d.created_at, d.id LIMIT 1) AS INTEGER) AS is_default
FROM chats c LEFT JOIN sessions s ON s.id = c.session_id AND s.task_id = ''
  AND EXISTS (SELECT 1 FROM agents a JOIN machines m ON m.id = a.machine_id
              WHERE a.id = s.agent_id AND m.owner_id = c.owner_id)
UNION ALL
SELECT 'workflow/' || w.id, w.owner_id, 'workflow', w.id,
       coalesce('chat/' || c.id, ''), coalesce('chat/' || c.id, 'workflow/' || w.id), '',
       w.requested_by = 'super' AND c.id IS NULL,
       coalesce(nullif(w.title, ''), w.name), w.state, w.error, w.created_at, w.updated_at, '', '/',
       0, 0, 0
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
       0
FROM tasks t
LEFT JOIN workflows w ON w.id = t.workflow_id AND w.owner_id = t.owner_id
LEFT JOIN chats c ON c.owner_id = t.owner_id AND c.id =
  CASE WHEN t.workflow_id <> '' AND w.requested_by = 'super' THEN w.chat_id
       WHEN t.workflow_id = '' AND t.requested_by = 'super' THEN t.chat_id END
LEFT JOIN projects p ON p.id = t.project_id AND p.owner_id = t.owner_id
LEFT JOIN sessions s ON s.id = t.session_id AND s.task_id = t.id AND s.agent_id = t.agent_id
  AND EXISTS (SELECT 1 FROM agents a JOIN machines m ON m.id = a.machine_id
              WHERE a.id = s.agent_id AND m.owner_id = t.owner_id);

CREATE TABLE public_session_issues (
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  session_id TEXT NOT NULL,
  issue      TEXT NOT NULL,
  PRIMARY KEY (owner_id, session_id)
) WITHOUT ROWID;

INSERT INTO public_session_issues
SELECT owner_id, id, 'Unresolved parent' FROM public_sessions WHERE read_only AND parent_id = '';

CREATE TABLE public_events (
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  session_id TEXT NOT NULL,
  seq        INTEGER NOT NULL CHECK (seq > 0),
  source_key TEXT NOT NULL,
  payload    TEXT NOT NULL CHECK (json_valid(payload)),
  PRIMARY KEY (owner_id, session_id, seq),
  UNIQUE (owner_id, session_id, source_key)
) WITHOUT ROWID;

CREATE VIEW public_event_writes AS
SELECT owner_id, session_id, source_key, payload FROM public_events;

CREATE TRIGGER append_public_event INSTEAD OF INSERT ON public_event_writes
BEGIN
  INSERT INTO public_events(owner_id, session_id, seq, source_key, payload)
  VALUES (NEW.owner_id, NEW.session_id,
          (SELECT coalesce(max(seq), 0) + 1 FROM public_events
           WHERE owner_id = NEW.owner_id AND session_id = NEW.session_id),
          NEW.source_key, NEW.payload)
  ON CONFLICT (owner_id, session_id, source_key) DO NOTHING;
END;

CREATE VIEW public_runtime_events AS
SELECT m.owner_id, coalesce('task/' || t.id, 'chat/' || c.id) AS session_id,
       'runtime/' || e.session_id || '/' || e.seq AS source_key,
       e.session_id AS runtime_id, e.seq AS source_seq,
       json_object(
         'sessionId', coalesce('task/' || t.id, 'chat/' || c.id),
         'update', json(CASE WHEN p.message_id IS NOT NULL OR human.id IS NOT NULL THEN
             json_object('sessionUpdate', 'user_message', 'messageId', coalesce(p.message_id, human.id))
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
LEFT JOIN messages human ON human.id = i.message_id AND human.chat_id = c.id AND human.owner_id = c.owner_id
WHERE (t.id IS NOT NULL OR c.id IS NOT NULL)
  AND e.type NOT IN ('subagent_update', 'session_message', 'session_info_update', 'replay_complete')
  AND e.type NOT GLOB '*_chunk';

CREATE VIEW public_chat_messages AS
SELECT m.id, m.owner_id, m.seq, 'chat/' || m.chat_id AS chat_session, m.author_kind, m.text, m.payload,
       coalesce('task/' || t.id, 'workflow/' || w.id) AS sender,
       replace(m.created_at, ' ', 'T') AS at,
       json_object(
         'id', m.id, 'chat_id', m.chat_id, 'seq', m.seq, 'kind', m.kind, 'text', m.text,
         'author', json_object('kind', m.author_kind, 'id', m.author_id),
         'created_at', replace(m.created_at, ' ', 'T'), 'update', json(nullif(m.payload, ''))
       ) AS message
FROM messages m JOIN chats c ON c.id = m.chat_id AND c.owner_id = m.owner_id
LEFT JOIN tasks t ON t.id = json_extract(nullif(m.payload, ''), '$.sessionId')
  AND m.author_kind = 'system'
  AND t.owner_id = m.owner_id AND t.requested_by = 'super' AND t.chat_id = c.id AND t.workflow_id = ''
  AND json_extract(nullif(m.payload, ''), '$._meta."solax.dev/child".kind') = 'task'
LEFT JOIN workflows w ON w.id = json_extract(nullif(m.payload, ''), '$.sessionId')
  AND m.author_kind = 'system'
  AND w.owner_id = m.owner_id AND w.requested_by = 'super' AND w.chat_id = c.id
  AND json_extract(nullif(m.payload, ''), '$._meta."solax.dev/child".kind') = 'workflow';

CREATE VIEW public_message_events AS
SELECT m.owner_id, m.chat_session AS session_id, 'message/' || m.id AS source_key,
       m.id AS message_id, m.seq AS source_seq,
       json_object(
         'sessionId', m.chat_session,
         'update', json(CASE
           WHEN m.sender IS NOT NULL THEN json_object(
             'sessionUpdate', 'session_message', 'senderSessionId', m.sender, 'recipientSessionId', m.chat_session,
             'messageId', m.id, 'senderMessageId', 'report/' || m.id,
             'content', json_array(json_object('type', 'text', 'text', m.text)))
           WHEN json_extract(nullif(m.payload, ''), '$.sessionUpdate') IN ('agent_message', 'user_message')
             THEN m.payload
           ELSE json_object(
             'sessionUpdate', CASE WHEN m.author_kind = 'human' THEN 'user_message' ELSE 'agent_message' END,
             'messageId', m.id, 'content', json_array(json_object('type', 'text', 'text', m.text)))
           END),
         '_meta', json_object('solax.dev/event', json_object('at', m.at), 'solax.dev/message', json(m.message))
       ) AS payload
FROM public_chat_messages m
UNION ALL
SELECT m.owner_id, m.sender, 'report/' || m.id, m.id, m.seq,
       json_object(
         'sessionId', m.sender,
         'update', json_object(
           'sessionUpdate', 'session_message', 'senderSessionId', m.sender, 'recipientSessionId', m.chat_session,
           'messageId', 'report/' || m.id, 'recipientMessageId', m.id,
           'content', json_array(json_object('type', 'text', 'text', m.text))),
         '_meta', json_object('solax.dev/event', json_object('at', m.at))
       )
FROM public_chat_messages m WHERE m.sender IS NOT NULL;

CREATE VIEW public_step_events AS
SELECT w.owner_id, 'workflow/' || s.workflow_id AS session_id,
       'step/' || s.step_key || '/' || s.state AS source_key, s.workflow_id, s.step_key, s.seq AS source_seq,
       json_object(
         'sessionId', 'workflow/' || s.workflow_id,
         'update', json_object(
           'sessionUpdate', 'tool_call_update', 'toolCallId', s.step_key,
           'title', coalesce(nullif(s.label, ''), json_extract(nullif(s.question, ''), '$.prompt'), s.kind),
           'status', CASE s.state WHEN 'pending' THEN 'in_progress' WHEN 'done' THEN 'completed' ELSE 'failed' END,
           'rawOutput', json(nullif(s.output_json, '')),
           '_meta', json_object('solax.dev/step', json_object(
             'workflowId', s.workflow_id, 'stepKey', s.step_key, 'seq', s.seq, 'kind', s.kind,
             'phase', s.phase, 'question', json(nullif(s.question, '')),
             'sessionId', CASE WHEN s.kind IN ('task', 'reply') AND s.target_id <> '' THEN 'task/' || s.target_id END
           ))),
         '_meta', json_object('solax.dev/event', json_object('at', replace(s.updated_at, ' ', 'T')))
       ) AS payload
FROM workflow_steps s JOIN workflows w ON w.id = s.workflow_id
UNION ALL
SELECT w.owner_id, CASE WHEN outgoing THEN 'task/' || t.id ELSE 'workflow/' || w.id END,
       'task-report/' || s.step_key, s.workflow_id, s.step_key, s.seq,
       json_object(
         'sessionId', CASE WHEN outgoing THEN 'task/' || t.id ELSE 'workflow/' || w.id END,
         'update', json_object(
           'sessionUpdate', 'session_message', 'senderSessionId', 'task/' || t.id, 'recipientSessionId', 'workflow/' || w.id,
           'messageId', CASE WHEN outgoing THEN 'sent/' ELSE 'received/' END || s.step_key,
           CASE WHEN outgoing THEN 'recipientMessageId' ELSE 'senderMessageId' END,
           CASE WHEN outgoing THEN 'received/' ELSE 'sent/' END || s.step_key,
           'content', json_array(json_object('type', 'text', 'text', coalesce(
             nullif(json_extract(s.output_json, '$.error'), ''),
             nullif(json_extract(s.output_json, '$.result'), ''), s.output_json)))),
         '_meta', json_object('solax.dev/event', json_object('at', replace(s.updated_at, ' ', 'T')))
       )
FROM workflow_steps s JOIN workflows w ON w.id = s.workflow_id
JOIN tasks t ON t.id = s.target_id AND t.workflow_id = w.id AND t.owner_id = w.owner_id
CROSS JOIN (SELECT 0 AS outgoing UNION ALL SELECT 1)
WHERE s.state = 'done' AND s.kind IN ('task', 'reply') AND s.output_json <> '';

CREATE VIEW public_result_events AS
SELECT w.owner_id, 'workflow/' || w.id AS session_id, 'result/' || w.id AS source_key, w.id AS workflow_id,
       json_object(
         'sessionId', 'workflow/' || w.id,
         'update', json_object(
           'sessionUpdate', 'agent_message', 'messageId', 'result/' || w.id,
           'content', json_array(json_object('type', 'text', 'text', coalesce(nullif(w.error, ''), w.result)))),
         '_meta', json_object('solax.dev/event', json_object('at', replace(w.updated_at, ' ', 'T')))
       ) AS payload
FROM workflows w WHERE w.state IN ('done', 'failed') AND (w.result NOT IN ('', 'null') OR w.error <> '');

CREATE VIEW public_prompt_events AS
SELECT p.owner_id, p.session_id, 'prompt/' || p.message_id AS source_key, p.message_id,
       json_object(
         'sessionId', p.session_id,
         'update', json_object(
           'sessionUpdate', 'user_message', 'messageId', p.message_id,
           'content', json_array(json_object('type', 'text', 'text', p.text))),
         '_meta', json_object('solax.dev/event', json_object('at', replace(p.created_at, ' ', 'T')))
       ) AS payload
FROM acp_prompts p
WHERE p.session_id NOT LIKE 'chat/%';

INSERT INTO public_event_writes
SELECT owner_id, session_id, source_key, payload
FROM (
  SELECT *, max(julianday(json_extract(payload, '$._meta."solax.dev/event".at')))
              OVER (PARTITION BY owner_id, session_id, source_type ORDER BY source_seq, source_key) AS at
  FROM (
    SELECT owner_id, session_id, source_key, payload, 'runtime' AS source_type, source_seq FROM public_runtime_events
    UNION ALL
    SELECT owner_id, session_id, source_key, payload, 'message', source_seq FROM public_message_events
    UNION ALL
    SELECT owner_id, session_id, source_key, payload, 'step', source_seq FROM public_step_events
    UNION ALL
    SELECT owner_id, session_id, source_key, payload, 'result', 0 FROM public_result_events
    UNION ALL
    SELECT owner_id, session_id, source_key, payload, 'prompt', 0 FROM public_prompt_events
  )
) ORDER BY owner_id, session_id, at, source_type, source_seq, source_key;

CREATE TEMP TABLE public_history_check (
  sources INTEGER NOT NULL,
  events  INTEGER NOT NULL CHECK (events = sources),
  invalid INTEGER NOT NULL CHECK (invalid = 0)
);

INSERT INTO public_history_check
SELECT (SELECT count(*) FROM public_runtime_events) + (SELECT count(*) FROM public_message_events)
     + (SELECT count(*) FROM public_step_events) + (SELECT count(*) FROM public_result_events)
     + (SELECT count(*) FROM public_prompt_events),
       (SELECT count(*) FROM public_events), (SELECT count(*) FROM pragma_foreign_key_check);

DROP TABLE public_history_check;

CREATE TRIGGER record_runtime_event AFTER INSERT ON session_events
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_runtime_events
  WHERE runtime_id = NEW.session_id AND source_seq = NEW.seq;
END;

CREATE TRIGGER record_chat_message AFTER INSERT ON messages
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_message_events WHERE message_id = NEW.id;
END;

CREATE TRIGGER remove_chat_message AFTER DELETE ON messages WHEN OLD.author_kind = 'human'
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, 'delete/' || OLD.id, json_object(
    'sessionId', session_id,
    'update', json_object('sessionUpdate', 'user_message', 'messageId', OLD.id, 'content', NULL))
  FROM public_events WHERE owner_id = OLD.owner_id AND session_id = 'chat/' || OLD.chat_id
    AND source_key = 'message/' || OLD.id;
  DELETE FROM public_events WHERE owner_id = OLD.owner_id AND session_id = 'chat/' || OLD.chat_id
    AND source_key = 'message/' || OLD.id;
END;

CREATE TRIGGER record_step_start AFTER INSERT ON workflow_steps
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_step_events
  WHERE workflow_id = NEW.workflow_id AND step_key = NEW.step_key;
END;

CREATE TRIGGER record_step_end AFTER UPDATE OF state ON workflow_steps WHEN NEW.state <> OLD.state
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_step_events
  WHERE workflow_id = NEW.workflow_id AND step_key = NEW.step_key;
END;

CREATE TRIGGER record_workflow_result AFTER UPDATE OF state ON workflows WHEN NEW.state <> OLD.state
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_result_events WHERE workflow_id = NEW.id;
END;

CREATE TRIGGER record_prompt AFTER INSERT ON acp_prompts
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_prompt_events
  WHERE owner_id = NEW.owner_id AND session_id = NEW.session_id AND message_id = NEW.message_id;
END;
