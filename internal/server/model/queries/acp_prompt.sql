-- name: CreateACPDraft :exec
INSERT INTO acp_drafts (owner_id, session_id, kind, object_id, agent_id, project_id,
                        workflow_name, source, resume_from, args_json, created_at, actor_kind, actor_session_id,
                        model, effort)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetACPDraft :one
SELECT * FROM acp_drafts WHERE owner_id = ? AND session_id = ?;

-- name: UpdateACPDraftConfig :exec
UPDATE acp_drafts SET model = ?, effort = ? WHERE owner_id = ? AND session_id = ?;

-- name: DeleteACPDraft :exec
DELETE FROM acp_drafts WHERE owner_id = ? AND session_id = ?;

-- name: ConsumeACPDraft :one
DELETE FROM acp_drafts WHERE owner_id = ? AND session_id = ? RETURNING *;

-- name: SaveACPPrompt :exec
INSERT INTO acp_prompts (owner_id, session_id, idempotency_key, digest, message_id,
                         text, content_json, target_id, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetACPPrompt :one
SELECT * FROM acp_prompts WHERE owner_id = ? AND session_id = ? AND idempotency_key = ?;

-- name: OwnerSuperAgent :one
SELECT a.* FROM agents a JOIN machines m ON m.id = a.machine_id
WHERE m.owner_id = ? AND a.role = 'super' AND a.deleted = 0
ORDER BY a.name LIMIT 1;

-- name: GetOwnedChat :one
SELECT * FROM chats WHERE owner_id = ? AND id = ?;

-- name: RetireSessionInputs :exec
UPDATE inputs SET sent = 1, consumed = 1
WHERE session_id = ? AND (sent = 0 OR consumed = 0);
