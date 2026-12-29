-- The link that moves an account to a new sign-in email (contracts/api.md "Changing the sign-in email").
ALTER TABLE one_time_tokens DROP CONSTRAINT one_time_tokens_purpose_check;
ALTER TABLE one_time_tokens ADD CONSTRAINT one_time_tokens_purpose_check
    CHECK (purpose IN ('verify_email', 'change_email', 'reset_password', 'magic_link', 'oauth_login', 'oauth_link', 'mfa'));
