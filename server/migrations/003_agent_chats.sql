CREATE TABLE IF NOT EXISTS agent_chats (
    id uuid PRIMARY KEY,
    version integer NOT NULL CHECK (version > 0),
    payload jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS agent_chats_updated_at_idx ON agent_chats (updated_at);
