DROP INDEX IF EXISTS projects_name;
CREATE UNIQUE INDEX projects_name ON projects(owner_id, machine_id, name) WHERE deleted = 0;
