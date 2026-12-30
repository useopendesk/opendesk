-- Signing in with a code or link sent by email (contracts/api.md "Sign in by email"). A row is
-- one request. The code is accepted only with the secret the asking browser holds; the link
-- stands on its own. Both work once, for ten minutes.
CREATE TABLE email_sign_ins (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email        text NOT NULL,
    session_hash bytea NOT NULL UNIQUE,
    code_hash    bytea,
    link_hash    bytea UNIQUE,
    attempts     int NOT NULL DEFAULT 0,
    -- App path to land on after signing in.
    redirect_to  text NOT NULL DEFAULT '',
    -- Set once the address is proven but has no account yet: what its owner creates one with.
    signup_hash  bytea UNIQUE,
    used_at      timestamptz,
    expires_at   timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX email_sign_ins_expires_idx ON email_sign_ins(expires_at);

-- An AI agent asking for an API key on someone's behalf (contracts/agent.md "Sign-up from an
-- agent"). It ends in one of two ways: the person reads the agent the code emailed to them,
-- which opens a new account and workspace, or an admin approves the request in the app.
-- The key itself is made when the agent collects it and is never stored here.
CREATE TABLE agent_requests (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_hash    bytea NOT NULL UNIQUE,
    user_code      text NOT NULL UNIQUE,
    client_name    text NOT NULL,
    email          text NOT NULL DEFAULT '',
    workspace_name text NOT NULL DEFAULT '',
    scopes         text[] NOT NULL,
    code_hash      bytea,
    attempts       int NOT NULL DEFAULT 0,
    status         text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'denied', 'collected')),
    ip             text NOT NULL DEFAULT '',
    -- Who approved it and for which workspace.
    user_id        uuid REFERENCES users(id) ON DELETE CASCADE,
    workspace_id   uuid REFERENCES workspaces(id) ON DELETE CASCADE,
    decided_at     timestamptz,
    expires_at     timestamptz NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX agent_requests_expires_idx ON agent_requests(expires_at);
