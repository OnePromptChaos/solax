# Move an early fork database to the upstream migration order

This is only for a database from the early task-number fork. Normal
upstream databases do not need this repair.

Stop the server. Back up the database. Do not run the repair on the
original database. Make a copy of the database after the server stops.
If a WAL file is present, copy it with the database.

Read the migration records on the copy:

```sh
sqlite3 /path/to/copy.db \
  'SELECT version, name FROM schema_migrations WHERE version >= 17 ORDER BY version'
```

Continue only if version 17 is `0017_task_number.sql`. If version 18
exists, continue only if its name is `0018_input_staging.sql`. Stop if you
see a higher version. A fork with more migrations needs a separate
upgrade path.

Check the columns on the copy:

```sh
sqlite3 /path/to/copy.db 'PRAGMA table_info(tasks); PRAGMA table_info(inputs);'
```

The task table must have `number`. If only version 17 exists, the
input table must not have `author`, `consumed` or `message_id`. If
both versions exist, the input table must have all three columns.

For a copy with only version 17, run the following in the upstream
repository. The command applies input staging and records both
migrations in the upstream order.

```sh
sqlite3 -bail /path/to/copy.db <<'SQL'
BEGIN IMMEDIATE;
.read internal/server/model/migrations/0017_input_staging.sql
UPDATE schema_migrations
SET version = 18, name = '0018_task_number.sql'
WHERE version = 17 AND name = '0017_task_number.sql';
INSERT INTO schema_migrations(version, name, applied_at)
VALUES (17, '0017_input_staging.sql', unixepoch() * 1000);
COMMIT;
PRAGMA quick_check;
SQL
```

For a copy that already has both versions, run the following. The
schema is already correct. The command only fixes the records.

```sh
sqlite3 -bail /path/to/copy.db <<'SQL'
BEGIN IMMEDIATE;
UPDATE schema_migrations
SET name = '0017_input_staging.sql'
WHERE version = 17 AND name = '0017_task_number.sql';
UPDATE schema_migrations
SET name = '0018_task_number.sql'
WHERE version = 18 AND name = '0018_input_staging.sql';
COMMIT;
PRAGMA quick_check;
SQL
```

Check that both migration records have the new names. Start the upstream
server on the copy with a test port. Verify that existing task numbers
and pending inputs still match the original. Keep the original backup
when you switch to the verified database.
