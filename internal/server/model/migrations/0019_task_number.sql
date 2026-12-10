ALTER TABLE tasks ADD COLUMN number INTEGER NOT NULL DEFAULT 0;

UPDATE tasks
SET number = (
    SELECT COUNT(*)
    FROM tasks t2
    WHERE t2.owner_id = tasks.owner_id
      AND (t2.created_at < tasks.created_at OR (t2.created_at = tasks.created_at AND t2.id <= tasks.id))
);

CREATE UNIQUE INDEX idx_tasks_owner_number ON tasks(owner_id, number) WHERE number > 0;
