-- The only mail accounts collab:draft reads and drafts in; NULL is every account the key's
-- creator sees.
ALTER TABLE api_keys ADD COLUMN draft_account_ids uuid[];

-- Set on the key that holds what an AI client connected with OAuth may do in its member's mail
-- (contracts/agent.md "Mail while connecting"). Nobody has its secret, and it outlives the grant
-- as the author of the client's drafts, so this is no foreign key.
ALTER TABLE api_keys ADD COLUMN oauth_grant_id uuid;
CREATE UNIQUE INDEX api_keys_oauth_grant_idx ON api_keys (oauth_grant_id) WHERE oauth_grant_id IS NOT NULL;

-- The accounts the person picked while approving an agent.
ALTER TABLE agent_requests ADD COLUMN mail_account_ids uuid[] NOT NULL DEFAULT '{}';
