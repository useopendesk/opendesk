-- Older email of a mailbox (contracts/api.md "Older email"): one import per mailbox that
-- brings the mail its live sync never reads in as closed tickets. Gone with its mailbox, and
-- when the mailbox moves to another account, server or way of receiving.
CREATE TABLE mailbox_history (
    mailbox_id      uuid PRIMARY KEY REFERENCES mailboxes(id) ON DELETE CASCADE,
    workspace_id    uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    requested_by    uuid REFERENCES users(id) ON DELETE SET NULL,
    status          text NOT NULL CHECK (status IN ('waiting', 'running', 'paused', 'done', 'failed', 'canceled', 'undoing', 'undone')),
    -- listing finds the emails in the folders, importing brings their conversations over.
    phase           text NOT NULL DEFAULT 'listing' CHECK (phase IN ('listing', 'importing')),
    -- Mail from then on; NULL = all mail.
    since           timestamptz,
    folders         text[] NOT NULL DEFAULT '{}',
    -- The folder with the team's own answers; '' when the server has none we know of.
    sent_folder     text NOT NULL DEFAULT '',
    -- Folders the server refused to open.
    skipped_folders text[] NOT NULL DEFAULT '{}',
    -- Where listing goes on, per folder.
    cursor          jsonb NOT NULL DEFAULT '{}',
    started_at      timestamptz NOT NULL DEFAULT now(),
    finished_at     timestamptz,
    -- The run that holds the import, until when, and when the next one may start.
    run_id          uuid,
    lease_until     timestamptz,
    next_run_at     timestamptz,
    failures        integer NOT NULL DEFAULT 0,
    last_error      text NOT NULL DEFAULT '',
    reached         timestamptz,
    conversations   integer NOT NULL DEFAULT 0,
    total           integer NOT NULL DEFAULT 0,
    imported        integer NOT NULL DEFAULT 0,
    present         integer NOT NULL DEFAULT 0,
    skipped         integer NOT NULL DEFAULT 0,
    too_large       integer NOT NULL DEFAULT 0,
    unreadable      integer NOT NULL DEFAULT 0,
    files_left_out  integer NOT NULL DEFAULT 0,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mailbox_history_workspace_idx ON mailbox_history (workspace_id);
CREATE INDEX mailbox_history_active_idx ON mailbox_history (next_run_at) WHERE status IN ('waiting', 'running', 'undoing');

-- The emails an import found and what became of each. Kept after it ends, so going further
-- back later never brings one over twice and an undo knows what the import wrote.
CREATE TABLE mailbox_history_messages (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    mailbox_id     uuid NOT NULL REFERENCES mailbox_history(mailbox_id) ON DELETE CASCADE,
    workspace_id   uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    folder         text NOT NULL,
    -- The folder's UIDVALIDITY and the message's UID in it, or 0 and the provider's id.
    validity       bigint NOT NULL,
    remote_id      text NOT NULL,
    -- The provider's conversation (Gmail, Microsoft), for replies to join it there.
    remote_thread  text NOT NULL DEFAULT '',
    -- Written from the mailbox's own address to someone outside: the team's side.
    sent           boolean NOT NULL DEFAULT false,
    email_id       text NOT NULL DEFAULT '',
    refs           text[] NOT NULL DEFAULT '{}',
    from_email     text NOT NULL DEFAULT '',
    to_emails      text[] NOT NULL DEFAULT '{}',
    dated          timestamptz NOT NULL,
    size           bigint NOT NULL DEFAULT 0,
    state          text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'imported', 'present', 'skipped', 'too_large', 'unreadable')),
    reason         text NOT NULL DEFAULT '',
    -- What it became. Not foreign keys: the ticket and the message may be deleted or merged.
    ticket_id      uuid,
    message_id     uuid,
    ticket_created boolean NOT NULL DEFAULT false,
    -- Contacts that did not exist before it.
    contact_ids    uuid[] NOT NULL DEFAULT '{}',
    UNIQUE (mailbox_id, folder, validity, remote_id)
);
CREATE INDEX mailbox_history_messages_pending_idx ON mailbox_history_messages (mailbox_id, dated DESC, id DESC) WHERE state = 'pending';
CREATE INDEX mailbox_history_messages_email_idx ON mailbox_history_messages (mailbox_id, email_id);
CREATE INDEX mailbox_history_messages_refs_idx ON mailbox_history_messages USING gin (refs);
CREATE INDEX mailbox_history_messages_ticket_idx ON mailbox_history_messages (mailbox_id, ticket_id) WHERE ticket_id IS NOT NULL;
CREATE INDEX mailbox_history_messages_workspace_idx ON mailbox_history_messages (workspace_id);
