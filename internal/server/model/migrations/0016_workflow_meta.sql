ALTER TABLE workflows ADD COLUMN meta_json TEXT NOT NULL DEFAULT '{}';
UPDATE workflows SET meta_json = (
  SELECT s.meta_json FROM saved_workflows s WHERE s.owner_id = workflows.owner_id AND s.name = workflows.name
) WHERE EXISTS (
  SELECT 1 FROM saved_workflows s WHERE s.owner_id = workflows.owner_id AND s.name = workflows.name
);
