-- name: CreateACPDraft :exec
INSERT INTO acp_drafts (owner_id, session_id, kind, object_id, target_kind, bot_id, machine_id, runtime, project_id,
                        workflow_name, source, resume_from, args_json, created_at, actor_kind, actor_session_id,
                        model, effort)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetACPDraft :one
SELECT * FROM acp_drafts WHERE owner_id = ? AND session_id = ?;

-- name: GetACPDraftView :one
SELECT sqlc.embed(d),
       CAST(coalesce(m.id, '') AS TEXT) AS machine_found,
       CAST(coalesce(m.name, '') AS TEXT) AS machine_name,
       CAST(coalesce(b.id, '') AS TEXT) AS bot_found,
       CAST(coalesce(b.name, '') AS TEXT) AS bot_name
FROM acp_drafts d
LEFT JOIN machines m ON m.id = d.machine_id AND m.owner_id = d.owner_id
LEFT JOIN bots b ON b.id = d.bot_id AND b.machine_id = d.machine_id
WHERE d.owner_id = ? AND d.session_id = ?;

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

-- name: RetireSessionInputs :exec
UPDATE inputs SET sent = 1, consumed = 1
WHERE session_id = ? AND (sent = 0 OR consumed = 0);
