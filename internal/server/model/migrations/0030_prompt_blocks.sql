ALTER TABLE inputs ADD COLUMN blocks_json TEXT NOT NULL DEFAULT '';
ALTER TABLE acp_prompts ADD COLUMN content_json TEXT NOT NULL DEFAULT '';

DROP VIEW public_prompt_events;

CREATE VIEW public_prompt_events AS
SELECT p.owner_id, p.session_id, 'prompt/' || p.message_id AS source_key, p.message_id,
       json_object(
         'sessionId', p.session_id,
         'update', json_object(
           'sessionUpdate', 'user_message', 'messageId', p.message_id,
           'content', CASE WHEN p.content_json <> '' THEN json(p.content_json)
                           ELSE json_array(json_object('type', 'text', 'text', p.text)) END),
         '_meta', json_object('solax.dev/event', json_object('at', replace(p.created_at, ' ', 'T')))
       ) AS payload
FROM acp_prompts p
WHERE p.session_id NOT LIKE 'chat/%';
