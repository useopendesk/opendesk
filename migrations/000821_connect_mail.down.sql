ALTER TABLE agent_requests DROP COLUMN mail_account_ids;
-- Without these columns a limited key would reach every account and a connection's key would be listed.
DELETE FROM api_keys WHERE oauth_grant_id IS NOT NULL;
UPDATE api_keys SET scopes = array_remove(scopes, 'collab:draft') WHERE draft_account_ids IS NOT NULL;
UPDATE oauth_grants SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s NOT LIKE 'collab:%');
DROP INDEX api_keys_oauth_grant_idx;
ALTER TABLE api_keys DROP COLUMN oauth_grant_id;
ALTER TABLE api_keys DROP COLUMN draft_account_ids;
