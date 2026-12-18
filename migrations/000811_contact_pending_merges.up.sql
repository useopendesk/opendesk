-- A chat visitor who verified an address another contact holds merges into that contact once
-- their widget sessions have gone quiet, so the chat they are having is never cut off
-- (contracts/api.md "Merging on verification"). One row per visitor waiting to merge.
CREATE TABLE contact_pending_merges (
    workspace_id uuid NOT NULL,
    contact_id   uuid NOT NULL,
    email        citext NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, contact_id),
    FOREIGN KEY (workspace_id, contact_id) REFERENCES contacts(workspace_id, id) ON DELETE CASCADE
);
