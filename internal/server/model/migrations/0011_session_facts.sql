-- Solax schema v11: the facts that a session last saw.
-- Before a delivery to the Super Agent, the server compares these facts
-- with the current state of agents and machines, and sends only the
-- changes.
CREATE TABLE session_facts (
  session_id  TEXT NOT NULL,
  pos         INTEGER NOT NULL, -- each machine, then its agents
  object_id   TEXT NOT NULL,    -- agt_..., mch_...
  label       TEXT NOT NULL,    -- "agent coder@mac (claude)"
  state       TEXT NOT NULL,    -- "online", "offline", ...
  PRIMARY KEY (session_id, object_id)
);
