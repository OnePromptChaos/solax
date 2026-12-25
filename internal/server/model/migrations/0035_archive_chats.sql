UPDATE agents SET role = '' WHERE role = 'super';
UPDATE sessions SET closed = 1, live = 0, state = 'stopped', token_epoch = token_epoch + 1
WHERE task_id = '' AND id IN (SELECT session_id FROM chats);

DROP VIEW public_sessions;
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
LEFT JOIN sessions s ON s.id = t.session_id AND s.task_id = t.id AND s.agent_id = t.agent_id
  AND EXISTS (SELECT 1 FROM agents a JOIN machines m ON m.id = a.machine_id
              WHERE a.id = s.agent_id AND m.owner_id = t.owner_id);

UPDATE sessions SET closed = 1, live = 0, state = 'stopped', token_epoch = token_epoch + 1
WHERE task_id IN (SELECT business_id FROM public_sessions WHERE kind = 'task' AND read_only);

UPDATE inputs SET sent = 1, consumed = 1
WHERE consumed = 0 AND session_id IN (
  SELECT id FROM sessions WHERE closed = 1 AND
    (id IN (SELECT session_id FROM chats) OR task_id IN (
      SELECT business_id FROM public_sessions WHERE kind = 'task' AND read_only
    ))
);
UPDATE tasks SET state = 'cancelled'
WHERE state IN ('queued', 'running') AND id IN (
  SELECT business_id FROM public_sessions WHERE kind = 'task' AND read_only
);
UPDATE workflows SET state = 'cancelled'
WHERE state IN ('pending', 'running', 'waiting') AND id IN (
  SELECT business_id FROM public_sessions WHERE kind = 'workflow' AND read_only
);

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
