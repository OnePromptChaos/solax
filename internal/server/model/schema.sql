CREATE TABLE owners (
  id         TEXT PRIMARY KEY,
  created_at DATETIME NOT NULL
);

CREATE TABLE client_tokens (
  id         TEXT PRIMARY KEY,
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  name       TEXT NOT NULL,
  hash       TEXT NOT NULL UNIQUE,
  created_at DATETIME NOT NULL,
  last_used  DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  revoked    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE machines (
  id         TEXT PRIMARY KEY,
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  name       TEXT NOT NULL,
  state      TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  pair_code  TEXT NOT NULL DEFAULT '',
  pair_until DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  last_seen  DATETIME NOT NULL DEFAULT '0001-01-01 00:00:00+00:00',
  online     INTEGER NOT NULL DEFAULT 0,
  runtimes   TEXT NOT NULL DEFAULT '[]'
);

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

CREATE TABLE projects (
  id          TEXT PRIMARY KEY,
  owner_id    TEXT NOT NULL REFERENCES owners(id),
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  kind        TEXT NOT NULL,
  machine_id  TEXT NOT NULL DEFAULT '',
  path        TEXT NOT NULL DEFAULT '',
  deleted     INTEGER NOT NULL DEFAULT 0,
  created_at  DATETIME NOT NULL
);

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

CREATE TABLE session_events (
  session_id TEXT NOT NULL,
  seq        INTEGER NOT NULL,
  type       TEXT NOT NULL,
  payload    TEXT NOT NULL,
  PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;

CREATE TABLE inputs (
  id          TEXT PRIMARY KEY,
  session_id  TEXT NOT NULL,
  text        TEXT NOT NULL,
  sent        INTEGER NOT NULL DEFAULT 0,
  created_at  DATETIME NOT NULL,
  mode        TEXT NOT NULL DEFAULT 'follow_up',
  batch       TEXT NOT NULL DEFAULT '',
  system      INTEGER NOT NULL DEFAULT 0,
  author      TEXT NOT NULL DEFAULT '',
  consumed    INTEGER NOT NULL DEFAULT 0,
  message_id  TEXT NOT NULL DEFAULT '',
  blocks_json TEXT NOT NULL DEFAULT ''
);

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
  number            INTEGER NOT NULL DEFAULT 0,
  parent_session_id TEXT NOT NULL DEFAULT '',
  CHECK (
    (target_kind = 'bot' AND bot_id IS NOT NULL AND bot_id <> '')
    OR (target_kind = 'direct' AND bot_id IS NULL AND runtime <> '')
  )
);

CREATE TABLE workflows (
  id                TEXT PRIMARY KEY,
  owner_id          TEXT NOT NULL REFERENCES owners(id),
  requested_by      TEXT NOT NULL,
  name              TEXT NOT NULL DEFAULT '',
  title             TEXT NOT NULL DEFAULT '',
  source            TEXT NOT NULL,
  args_json         TEXT NOT NULL DEFAULT 'null',
  resume_from       TEXT NOT NULL DEFAULT '',
  state             TEXT NOT NULL,
  result            TEXT NOT NULL DEFAULT '',
  error             TEXT NOT NULL DEFAULT '',
  logs              TEXT NOT NULL DEFAULT '',
  log_seq           INTEGER NOT NULL DEFAULT 0,
  created_at        DATETIME NOT NULL,
  updated_at        DATETIME NOT NULL,
  meta_json         TEXT NOT NULL DEFAULT '{}',
  generation        INTEGER NOT NULL DEFAULT 0,
  parent_session_id TEXT NOT NULL DEFAULT ''
);

CREATE TABLE workflow_steps (
  workflow_id   TEXT NOT NULL REFERENCES workflows(id),
  step_key      TEXT NOT NULL,
  seq           INTEGER NOT NULL,
  kind          TEXT NOT NULL,
  fingerprint   TEXT NOT NULL,
  target_id     TEXT NOT NULL DEFAULT '',
  phase         TEXT NOT NULL DEFAULT '',
  label         TEXT NOT NULL DEFAULT '',
  state         TEXT NOT NULL,
  output_json   TEXT NOT NULL DEFAULT '',
  created_at    DATETIME NOT NULL,
  updated_at    DATETIME NOT NULL,
  loop          TEXT NOT NULL DEFAULT '',
  round         INTEGER NOT NULL DEFAULT 0,
  max_rounds    INTEGER NOT NULL DEFAULT 0,
  question      TEXT NOT NULL DEFAULT '',
  wake_at       DATETIME,
  schema_json   TEXT NOT NULL DEFAULT '',
  attempts      INTEGER NOT NULL DEFAULT 0,
  input_id      TEXT NOT NULL DEFAULT '',
  turn_id       TEXT NOT NULL DEFAULT '',
  release_order INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (workflow_id, step_key)
) WITHOUT ROWID;

CREATE TABLE saved_workflows (
  owner_id    TEXT NOT NULL REFERENCES owners(id),
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  meta_json   TEXT NOT NULL DEFAULT '{}',
  source      TEXT NOT NULL,
  created_at  DATETIME NOT NULL,
  updated_at  DATETIME NOT NULL,
  PRIMARY KEY (owner_id, name)
) WITHOUT ROWID;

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
  actor_kind       TEXT NOT NULL DEFAULT 'human' CHECK (actor_kind IN ('human', 'delegate')),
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

CREATE TABLE acp_prompts (
  owner_id        TEXT NOT NULL REFERENCES owners(id),
  session_id      TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  digest          TEXT NOT NULL,
  message_id      TEXT NOT NULL,
  text            TEXT NOT NULL,
  target_id       TEXT NOT NULL DEFAULT '',
  created_at      DATETIME NOT NULL,
  content_json    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (owner_id, session_id, idempotency_key),
  UNIQUE (owner_id, session_id, message_id)
) WITHOUT ROWID;

CREATE TABLE public_events (
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  session_id TEXT NOT NULL,
  seq        INTEGER NOT NULL CHECK (seq > 0),
  source_key TEXT NOT NULL,
  payload    TEXT NOT NULL CHECK (json_valid(payload)),
  PRIMARY KEY (owner_id, session_id, seq),
  UNIQUE (owner_id, session_id, source_key)
) WITHOUT ROWID;

CREATE TABLE public_sequences (
  owner_id   TEXT NOT NULL REFERENCES owners(id),
  session_id TEXT NOT NULL,
  high       INTEGER NOT NULL CHECK (high > 0),
  PRIMARY KEY (owner_id, session_id)
) WITHOUT ROWID;

CREATE INDEX acp_prompt_destination ON acp_prompts(
  owner_id, coalesce(nullif(target_id, ''), session_id), message_id
);

CREATE UNIQUE INDEX bots_live_name ON bots(name, machine_id) WHERE deleted = 0;

CREATE INDEX idx_sessions_bot ON sessions(bot_id) WHERE bot_id IS NOT NULL;
CREATE INDEX idx_sessions_machine ON sessions(machine_id);
CREATE UNIQUE INDEX idx_sessions_task ON sessions(task_id) WHERE task_id <> '';

CREATE UNIQUE INDEX idx_tasks_owner_number ON tasks(owner_id, number) WHERE number > 0;

CREATE INDEX inputs_active ON inputs(session_id) WHERE consumed = 0;
CREATE INDEX inputs_pending ON inputs(session_id, created_at) WHERE sent = 0;
CREATE INDEX inputs_unconsumed ON inputs(session_id, created_at) WHERE consumed = 0 AND system = 0 AND mode != 'note';
CREATE INDEX inputs_waking ON inputs(session_id) WHERE sent = 0 AND mode != 'note';

CREATE UNIQUE INDEX machines_pair_code ON machines(pair_code) WHERE pair_code <> '';
CREATE UNIQUE INDEX projects_name ON projects(owner_id, machine_id, name) WHERE deleted = 0;

CREATE INDEX tasks_owner ON tasks(owner_id, created_at);
CREATE INDEX tasks_parent ON tasks(owner_id, parent_session_id, created_at DESC, id DESC)
WHERE parent_session_id <> '' AND requested_by = 'delegate' AND workflow_id = '';
CREATE INDEX tasks_session ON tasks(session_id);
CREATE INDEX tasks_workflow ON tasks(workflow_id);

CREATE UNIQUE INDEX workflow_pending_turn ON workflow_steps(target_id)
WHERE state = 'pending' AND input_id <> '';
CREATE UNIQUE INDEX workflow_release_order ON workflow_steps(workflow_id, release_order)
WHERE release_order > 0;
CREATE INDEX workflow_target ON workflow_steps(target_id, workflow_id, state);

CREATE INDEX workflows_active ON workflows(state) WHERE state IN ('running', 'waiting');
CREATE INDEX workflows_owner ON workflows(owner_id, created_at);
CREATE INDEX workflows_parent ON workflows(owner_id, parent_session_id, created_at DESC, id DESC)
WHERE parent_session_id <> '' AND requested_by = 'delegate';
CREATE INDEX workflows_parent_name ON workflows(owner_id, parent_session_id, name, created_at DESC, id DESC)
WHERE parent_session_id <> '' AND requested_by = 'delegate';

CREATE VIEW public_event_writes AS
SELECT owner_id, session_id, source_key, payload FROM public_events;

CREATE VIEW public_workflow_parents AS
SELECT w.id, w.owner_id, coalesce('task/' || r.id, '') AS parent_id,
       (w.requested_by = 'delegate' OR w.parent_session_id <> '') AND r.id IS NULL AS read_only
FROM workflows w
LEFT JOIN tasks r ON w.requested_by = 'delegate' AND r.owner_id = w.owner_id
  AND w.parent_session_id GLOB 'task/*' AND r.id = substr(w.parent_session_id, 6)
  AND r.requested_by = 'human' AND r.workflow_id = '' AND r.parent_session_id = '';

CREATE VIEW public_sessions AS
SELECT CAST('workflow/' || w.id AS TEXT) AS id,
       w.owner_id,
       'workflow' AS kind,
       w.id AS business_id,
       CAST(link.parent_id AS TEXT) AS parent_id,
       CAST(coalesce(nullif(link.parent_id, ''), 'workflow/' || w.id) AS TEXT) AS root_id,
       '' AS runtime_id,
       CAST(link.read_only AS INTEGER) AS read_only,
       CAST(coalesce(nullif(w.title, ''), w.name) AS TEXT) AS title,
       CAST(w.state AS TEXT) AS state,
       w.error,
       w.created_at,
       w.updated_at,
       '' AS project_id,
       '/' AS cwd,
       0 AS number,
       0 AS awaited
FROM workflows w
JOIN public_workflow_parents link ON link.id = w.id
UNION ALL
SELECT 'task/' || t.id,
       t.owner_id,
       'task',
       t.id,
       coalesce('workflow/' || w.id, 'task/' || r.id, ''),
       coalesce(nullif(w.parent_id, ''), 'workflow/' || w.id, 'task/' || r.id, 'task/' || t.id),
       coalesce(s.id, ''),
       CASE WHEN t.workflow_id <> '' OR t.requested_by = 'workflow'
            THEN w.id IS NULL OR w.read_only
            ELSE (t.requested_by = 'delegate' OR t.parent_session_id <> '') AND r.id IS NULL END,
       t.title,
       t.state,
       t.error,
       t.created_at,
       t.updated_at,
       t.project_id,
       CASE WHEN p.path LIKE '/%' THEN p.path ELSE '/' END,
       t.number,
       EXISTS (SELECT 1 FROM workflow_steps step
               WHERE step.workflow_id = w.id AND step.target_id = t.id AND step.state = 'pending')
FROM tasks t
LEFT JOIN public_workflow_parents w ON w.id = t.workflow_id AND w.owner_id = t.owner_id
LEFT JOIN tasks r ON t.workflow_id = '' AND t.requested_by = 'delegate' AND r.owner_id = t.owner_id
  AND t.parent_session_id GLOB 'task/*' AND r.id = substr(t.parent_session_id, 6)
  AND r.requested_by = 'human' AND r.workflow_id = '' AND r.parent_session_id = ''
LEFT JOIN projects p ON p.id = t.project_id AND p.owner_id = t.owner_id
LEFT JOIN sessions s ON s.id = t.session_id AND s.task_id = t.id AND s.machine_id = t.machine_id
  AND EXISTS (SELECT 1 FROM machines m WHERE m.id = s.machine_id AND m.owner_id = t.owner_id);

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
WHERE p.target_id = ''
   OR EXISTS (
     SELECT 1 FROM public_sessions child
     WHERE child.owner_id = p.owner_id AND child.id = p.target_id AND child.kind = 'task'
       AND child.parent_id = p.session_id AND child.root_id = p.session_id AND NOT child.read_only
   );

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

CREATE VIEW public_runtime_events AS
SELECT m.owner_id, 'task/' || t.id AS session_id,
       'runtime/' || e.session_id || '/' || e.seq AS source_key,
       e.session_id AS runtime_id, e.seq AS source_seq,
       CASE WHEN i.system = 1 THEN 1
            WHEN p.target_id <> '' AND json_type(e.payload, '$.update.content') IS NOT 'null'
              AND json_type(e.payload, '$.update._meta') IS NULL THEN 1
            ELSE 0 END AS hidden,
       json_object(
         'sessionId', 'task/' || t.id,
         'update', json(CASE WHEN p.message_id IS NOT NULL THEN
             json_set(CASE WHEN json_type(e.payload, '$.update.content') = 'array'
               THEN json_remove(json_extract(e.payload, '$.update'), '$.content')
               ELSE json_extract(e.payload, '$.update') END,
               '$.messageId', p.message_id)
           ELSE json_remove(json_extract(e.payload, '$.update'), '$.ref.native_id', '$.ref.path') END),
         '_meta', json_object(
           'solax.dev/event', json_extract(e.payload, '$._meta."solax.dev/event"'),
           'solax.dev/runtime', json_object('id', e.session_id, 'seq', e.seq)
         )
       ) AS payload
FROM session_events e
JOIN sessions s ON s.id = e.session_id
JOIN machines m ON m.id = s.machine_id
JOIN tasks t ON t.id = s.task_id AND t.session_id = s.id AND t.machine_id = s.machine_id AND t.owner_id = m.owner_id
LEFT JOIN acp_prompts p ON e.type = 'user_message' AND p.owner_id = t.owner_id
  AND coalesce(nullif(p.target_id, ''), p.session_id) = 'task/' || t.id
  AND p.message_id = json_extract(e.payload, '$.update.messageId')
LEFT JOIN inputs i ON e.type = 'user_message' AND i.session_id = s.id AND i.id = json_extract(e.payload, '$.update.messageId')
WHERE e.type NOT IN ('subagent_update', 'session_message', 'session_info_update', 'replay_complete')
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

CREATE TRIGGER record_step_end AFTER UPDATE OF state ON workflow_steps WHEN NEW.state <> OLD.state
BEGIN
  INSERT INTO public_event_writes
  SELECT owner_id, session_id, source_key, payload FROM public_step_events
  WHERE workflow_id = NEW.workflow_id AND step_key = NEW.step_key;
END;

CREATE TRIGGER record_step_start AFTER INSERT ON workflow_steps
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
