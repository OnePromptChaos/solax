PRAGMA defer_foreign_keys = ON;

DROP TRIGGER IF EXISTS record_runtime_event;
DROP TRIGGER IF EXISTS record_chat_message;
DROP TRIGGER IF EXISTS record_prompt;
DROP TRIGGER IF EXISTS record_step_start;
DROP TRIGGER IF EXISTS record_step_end;
DROP TRIGGER IF EXISTS retract_task_input;

DROP VIEW IF EXISTS public_message_events;
DROP VIEW IF EXISTS public_chat_messages;
DROP VIEW IF EXISTS public_prompt_events;
DROP VIEW IF EXISTS public_runtime_events;
DROP VIEW IF EXISTS public_step_events;
DROP VIEW IF EXISTS public_sessions;
DROP VIEW IF EXISTS public_workflow_parents;
DROP VIEW IF EXISTS public_chats;

CREATE TABLE bots (
  id             TEXT PRIMARY KEY,
  machine_id     TEXT NOT NULL REFERENCES machines(id),
  name           TEXT NOT NULL,
  runtime        TEXT NOT NULL,
  model          TEXT NOT NULL DEFAULT '',
  description    TEXT NOT NULL DEFAULT '',
  options        TEXT NOT NULL DEFAULT '{}',
  deleted        INTEGER NOT NULL DEFAULT 0,
  created_at     DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  instructions   TEXT NOT NULL DEFAULT '',
  max_concurrent INTEGER NOT NULL DEFAULT 4,
  effort         TEXT NOT NULL DEFAULT ''
);

INSERT INTO bots (
  id, machine_id, name, runtime, model, description, options,
  deleted, created_at, instructions, max_concurrent, effort
)
SELECT id, machine_id, name, runtime, model, description, options,
       deleted, created_at, instructions, max_concurrent, effort
FROM agents;

CREATE UNIQUE INDEX bots_live_name ON bots(name, machine_id) WHERE deleted = 0;

CREATE TEMP TABLE sessions_backup AS
SELECT s.id,
       'bot' AS target_kind,
       s.agent_id AS bot_id,
       a.machine_id,
       a.runtime,
       s.task_id, s.state, s.ref, s.live, s.last_seq, s.updated_at,
       s.model, s.effort, s.model_seq, s.effort_seq, s.closed, s.token_epoch
FROM sessions s
JOIN agents a ON a.id = s.agent_id;

DROP TABLE sessions;

CREATE TABLE sessions (
  id          TEXT PRIMARY KEY,
  target_kind TEXT NOT NULL DEFAULT 'bot' CHECK (target_kind IN ('direct', 'bot')),
  bot_id      TEXT REFERENCES bots(id),
  machine_id  TEXT NOT NULL REFERENCES machines(id),
  runtime     TEXT NOT NULL,
  task_id     TEXT NOT NULL DEFAULT '',
  state       TEXT NOT NULL,
  ref         TEXT NOT NULL DEFAULT '',
  live        INTEGER NOT NULL DEFAULT 0,
  last_seq    INTEGER NOT NULL DEFAULT 0,
  updated_at  DATETIME NOT NULL,
  model       TEXT NOT NULL DEFAULT '',
  effort      TEXT NOT NULL DEFAULT '',
  model_seq   INTEGER NOT NULL DEFAULT 0,
  effort_seq  INTEGER NOT NULL DEFAULT 0,
  closed      INTEGER NOT NULL DEFAULT 0 CHECK (closed IN (0, 1)),
  token_epoch INTEGER NOT NULL DEFAULT 0 CHECK (token_epoch >= 0),
  CHECK (
    (target_kind = 'bot' AND bot_id IS NOT NULL AND bot_id <> '')
    OR (target_kind = 'direct' AND bot_id IS NULL AND runtime <> '')
  )
);

INSERT INTO sessions (
  id, target_kind, bot_id, machine_id, runtime, task_id, state, ref, live, last_seq,
  updated_at, model, effort, model_seq, effort_seq, closed, token_epoch
)
SELECT id, target_kind, bot_id, machine_id, runtime, task_id, state, ref, live, last_seq,
       updated_at, model, effort, model_seq, effort_seq, closed, token_epoch
FROM sessions_backup;
DROP TABLE sessions_backup;

CREATE INDEX idx_sessions_bot ON sessions(bot_id) WHERE bot_id IS NOT NULL;
CREATE INDEX idx_sessions_machine ON sessions(machine_id);
CREATE UNIQUE INDEX idx_sessions_task ON sessions(task_id) WHERE task_id <> '';

CREATE TEMP TABLE tasks_backup AS
SELECT t.id, t.owner_id,
       'bot' AS target_kind,
       t.agent_id AS bot_id,
       a.machine_id,
       a.runtime,
       t.session_id, t.requested_by, t.title, t.prompt, t.state, t.result, t.error,
       t.created_at, t.updated_at, t.turn_by, t.workflow_id, t.project_id,
       t.chat_id, t.number, t.parent_session_id
FROM tasks t
JOIN agents a ON a.id = t.agent_id;

DROP TABLE tasks;

CREATE TABLE tasks (
  id                TEXT PRIMARY KEY,
  owner_id          TEXT NOT NULL REFERENCES owners(id),
  target_kind       TEXT NOT NULL DEFAULT 'bot' CHECK (target_kind IN ('direct', 'bot')),
  bot_id            TEXT REFERENCES bots(id),
  machine_id        TEXT NOT NULL REFERENCES machines(id),
  runtime           TEXT NOT NULL,
  session_id        TEXT NOT NULL,
  requested_by      TEXT NOT NULL DEFAULT '',
  title             TEXT NOT NULL DEFAULT '',
  prompt            TEXT NOT NULL,
  state             TEXT NOT NULL,
  result            TEXT NOT NULL DEFAULT '',
  error             TEXT NOT NULL DEFAULT '',
  created_at        DATETIME NOT NULL,
  updated_at        DATETIME NOT NULL,
  turn_by           TEXT NOT NULL DEFAULT '',
  workflow_id       TEXT NOT NULL DEFAULT '',
  project_id        TEXT NOT NULL DEFAULT '',
  chat_id           TEXT NOT NULL DEFAULT '',
  number            INTEGER NOT NULL DEFAULT 0,
  parent_session_id TEXT NOT NULL DEFAULT '',
  CHECK (
    (target_kind = 'bot' AND bot_id IS NOT NULL AND bot_id <> '')
    OR (target_kind = 'direct' AND bot_id IS NULL AND runtime <> '')
  )
);

INSERT INTO tasks (
  id, owner_id, target_kind, bot_id, machine_id, runtime, session_id, requested_by,
  title, prompt, state, result, error, created_at, updated_at, turn_by,
  workflow_id, project_id, chat_id, number, parent_session_id
)
SELECT id, owner_id, target_kind, bot_id, machine_id, runtime, session_id, requested_by,
       title, prompt, state, result, error, created_at, updated_at, turn_by,
       workflow_id, project_id, chat_id, number, parent_session_id
FROM tasks_backup;
DROP TABLE tasks_backup;

CREATE UNIQUE INDEX idx_tasks_owner_number ON tasks(owner_id, number) WHERE number > 0;
CREATE INDEX tasks_owner ON tasks(owner_id, created_at);
CREATE INDEX tasks_parent ON tasks(owner_id, parent_session_id, created_at DESC, id DESC)
WHERE parent_session_id <> '' AND requested_by IN ('super', 'delegate') AND workflow_id = '';
CREATE INDEX tasks_session ON tasks(session_id);
CREATE INDEX tasks_workflow ON tasks(workflow_id);

CREATE TEMP TABLE acp_drafts_backup AS
SELECT d.owner_id, d.session_id, d.kind, d.object_id,
       CASE WHEN d.kind = 'task' THEN 'bot' ELSE '' END AS target_kind,
       d.agent_id AS bot_id,
       coalesce(a.machine_id, '') AS machine_id,
       coalesce(a.runtime, '') AS runtime,
       d.project_id, d.workflow_name, d.source, d.resume_from, d.args_json,
       d.created_at, d.actor_kind, d.actor_session_id, d.model, d.effort
FROM acp_drafts d
LEFT JOIN agents a ON d.kind = 'task' AND a.id = d.agent_id;

DROP TABLE acp_drafts;

CREATE TABLE acp_drafts (
  owner_id         TEXT NOT NULL REFERENCES owners(id),
  session_id       TEXT NOT NULL,
  kind             TEXT NOT NULL CHECK (kind IN ('task', 'workflow')),
  object_id        TEXT NOT NULL,
  target_kind      TEXT NOT NULL DEFAULT '' CHECK (target_kind IN ('', 'direct', 'bot')),
  bot_id           TEXT NOT NULL DEFAULT '',
  machine_id       TEXT NOT NULL DEFAULT '',
  runtime          TEXT NOT NULL DEFAULT '',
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
  CHECK (session_id = kind || '/' || object_id),
  CHECK (
    kind <> 'task'
    OR (target_kind = 'bot' AND bot_id <> '' AND machine_id <> '' AND runtime <> '')
    OR (target_kind = 'direct' AND bot_id = '' AND machine_id <> '' AND runtime <> '')
  )
) WITHOUT ROWID;

INSERT INTO acp_drafts (
  owner_id, session_id, kind, object_id, target_kind, bot_id, machine_id, runtime,
  project_id, workflow_name, source, resume_from, args_json,
  created_at, actor_kind, actor_session_id, model, effort
)
SELECT owner_id, session_id, kind, object_id, target_kind, bot_id, machine_id, runtime,
       project_id, workflow_name, source, resume_from, args_json,
       created_at, actor_kind, actor_session_id, model, effort
FROM acp_drafts_backup
WHERE kind <> 'task' OR (machine_id <> '' AND runtime <> '');
DROP TABLE acp_drafts_backup;

DROP TABLE agents;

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
  AND EXISTS (SELECT 1 FROM machines m WHERE m.id = s.machine_id AND m.owner_id = c.owner_id);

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
       '' AS parent_id, CAST('chat/' || c.id AS TEXT) AS root_id, '' AS runtime_id,
       1 AS read_only, c.title, 'idle' AS state,
       '' AS error, c.created_at, c.updated_at, '' AS project_id, '/' AS cwd,
       0 AS number, 0 AS awaited, 0 AS is_default, 0 AS busy, 0 AS queued
FROM public_chats c
UNION ALL
SELECT 'workflow/' || w.id, w.owner_id, 'workflow', w.id,
       link.parent_id, coalesce(nullif(link.parent_id, ''), 'workflow/' || w.id), '',
       link.read_only OR link.parent_id GLOB 'chat/*',
       coalesce(nullif(w.title, ''), w.name), w.state, w.error, w.created_at, w.updated_at, '', '/',
       0, 0, 0, 0, 0
FROM workflows w JOIN public_workflow_parents link ON link.id = w.id
UNION ALL
SELECT 'task/' || t.id, t.owner_id, 'task', t.id,
       coalesce('workflow/' || w.id, 'chat/' || c.id, 'task/' || r.id, ''),
       coalesce(nullif(w.parent_id, ''), 'workflow/' || w.id, 'chat/' || c.id, 'task/' || r.id, 'task/' || t.id),
       coalesce(s.id, ''),
       CASE WHEN t.workflow_id <> '' OR t.requested_by = 'workflow'
            THEN w.id IS NULL OR w.read_only OR w.parent_id GLOB 'chat/*'
            WHEN c.id IS NOT NULL THEN 1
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
LEFT JOIN sessions s ON s.id = t.session_id AND s.task_id = t.id AND s.machine_id = t.machine_id
  AND EXISTS (SELECT 1 FROM machines m WHERE m.id = s.machine_id AND m.owner_id = t.owner_id);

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
JOIN machines m ON m.id = s.machine_id
LEFT JOIN tasks t ON t.id = s.task_id AND t.session_id = s.id AND t.machine_id = s.machine_id AND t.owner_id = m.owner_id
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

CREATE TRIGGER record_chat_message AFTER INSERT ON messages
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_message_events WHERE message_id = NEW.id;
  SELECT RAISE(ABORT, 'Invalid child report')
  WHERE json_extract(nullif(NEW.payload, ''), '$.sessionUpdate') = 'session_message'
    AND NOT EXISTS (SELECT 1 FROM public_events WHERE owner_id = NEW.owner_id AND session_id = 'chat/' || NEW.chat_id
                    AND source_key = 'message/' || NEW.id);
END;

CREATE TRIGGER record_prompt AFTER INSERT ON acp_prompts
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_prompt_events
  WHERE owner_id = NEW.owner_id AND source_session_id = NEW.session_id AND message_id = NEW.message_id;
END;

CREATE TRIGGER record_runtime_event AFTER INSERT ON session_events
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_runtime_events
  WHERE runtime_id = NEW.session_id AND source_seq = NEW.seq AND NOT hidden;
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

CREATE TRIGGER retract_task_input AFTER DELETE ON inputs
WHEN OLD.system = 0 AND OLD.sent = 0
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, 'delete/' || OLD.id, json_object(
    'sessionId', session_id,
    'update', json_object('sessionUpdate', 'user_message', 'messageId', OLD.id, 'content', NULL))
  FROM public_events
  WHERE source_key = 'prompt/' || OLD.id AND session_id = (
    SELECT 'task/' || id FROM tasks WHERE session_id = OLD.session_id);
  DELETE FROM public_events
  WHERE source_key = 'prompt/' || OLD.id AND session_id = (
    SELECT 'task/' || id FROM tasks WHERE session_id = OLD.session_id);
END;
