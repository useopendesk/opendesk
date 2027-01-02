-- Companies a contact belongs to beside its primary one (contacts.company_id), which stays the one
-- a ticket, a reply's {{ company.* }} and the widget read.
CREATE TABLE contact_companies (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    contact_id   uuid NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
    company_id   uuid NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    -- The order they are shown in; clock_timestamp, so companies added together keep theirs.
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (contact_id, company_id)
);
CREATE INDEX contact_companies_company_idx ON contact_companies (company_id);

-- The primary company is never one of the others, whoever writes it: an other company that becomes
-- the primary swaps places with the one before it, so neither is lost.
CREATE FUNCTION contact_company_swap() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    place timestamptz;
BEGIN
    DELETE FROM contact_companies WHERE contact_id = NEW.id AND company_id = NEW.company_id RETURNING created_at INTO place;
    IF FOUND AND OLD.company_id IS NOT NULL THEN
        INSERT INTO contact_companies (workspace_id, contact_id, company_id, created_at)
            VALUES (NEW.workspace_id, NEW.id, OLD.company_id, place);
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER contacts_company_swap AFTER UPDATE OF company_id ON contacts
    FOR EACH ROW WHEN (NEW.company_id IS NOT NULL AND NEW.company_id IS DISTINCT FROM OLD.company_id)
    EXECUTE FUNCTION contact_company_swap();
