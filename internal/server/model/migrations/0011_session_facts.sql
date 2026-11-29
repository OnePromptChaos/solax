CREATE TABLE session_facts (
  session_id  TEXT NOT NULL,
  pos         INTEGER NOT NULL,
  object_id   TEXT NOT NULL,
  label       TEXT NOT NULL,
  state       TEXT NOT NULL,
  PRIMARY KEY (session_id, object_id)
);
