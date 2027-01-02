-- Extra phone numbers of a contact, beside its primary one (contacts.phone). A call or a WhatsApp
-- message from any of them lands on the contact. Unlike an address, a number may belong to several
-- contacts (an office line, a family's landline), so it is unique within one contact only.

-- What makes two written numbers the same one: the digits, without a trunk "(0)" and without the
-- 00 some write for +. A text without digits stands for itself.
CREATE FUNCTION phone_key(text) RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT COALESCE(
        NULLIF(regexp_replace(regexp_replace(replace($1, '(0)', ''), '[^0-9]', '', 'g'), '^00', ''), ''),
        lower(btrim($1))) $$;

CREATE TABLE contact_phones (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    contact_id   uuid NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
    phone        text NOT NULL CHECK (phone <> ''),
    number_key   text NOT NULL GENERATED ALWAYS AS (phone_key(phone)) STORED,
    -- The order they are shown in; clock_timestamp, so numbers added together keep theirs.
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (contact_id, number_key)
);
CREATE INDEX contact_phones_number_idx ON contact_phones (workspace_id, number_key);
