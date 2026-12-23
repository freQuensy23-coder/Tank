CREATE TABLE ops.agent_history (
    session_id text NOT NULL REFERENCES ops.agent_sessions(session_id),
    seq bigint NOT NULL,
    message_id text,
    attempt smallint NOT NULL DEFAULT 0,
    phase integer NOT NULL DEFAULT 0,
    kind text NOT NULL CHECK (kind IN ('user', 'assistant', 'tool_result', 'compaction')),
    call_id text,
    replaces_to bigint,
    content json NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, seq),
    CHECK ((kind = 'compaction') = (replaces_to IS NOT NULL)),
    CHECK ((kind = 'tool_result') = (call_id IS NOT NULL))
);
CREATE UNIQUE INDEX agent_history_tool_result ON ops.agent_history (session_id, call_id) WHERE kind = 'tool_result';
CREATE UNIQUE INDEX agent_history_user ON ops.agent_history (session_id, message_id, attempt) WHERE kind = 'user';
