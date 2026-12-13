ALTER TABLE workflows ADD COLUMN generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_steps ADD COLUMN release_order INTEGER NOT NULL DEFAULT 0;

UPDATE workflow_steps SET release_order = history.initial_order
FROM (
  SELECT workflow_id, CASE WHEN count(*) = 1 THEN 1 ELSE -1 END AS initial_order
  FROM workflow_steps JOIN workflows ON workflows.id = workflow_id
  WHERE workflows.state IN ('running', 'waiting') AND workflow_steps.state IN ('done', 'failed')
  GROUP BY workflow_id
) AS history
WHERE workflow_steps.workflow_id = history.workflow_id AND workflow_steps.state IN ('done', 'failed');

CREATE UNIQUE INDEX workflow_release_order ON workflow_steps(workflow_id, release_order)
WHERE release_order > 0;
