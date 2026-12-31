-- An open ticket is new until a person starts on it, then in progress (contracts/api.md
-- "Ticket statuses"). started_at is when that was; the status stays open either way.
ALTER TABLE tickets ADD COLUMN started_at timestamptz;

-- Tickets a person answered, took themselves or moved on from open were started. The rest
-- of the open ones are new.
UPDATE tickets SET started_at = COALESCE(first_responded_at, solved_at, updated_at)
WHERE first_responded_at IS NOT NULL OR status <> 'open';

UPDATE tickets t SET started_at = a.at
FROM (SELECT ticket_id, min(created_at) AS at FROM activities
      WHERE type = 'assigned' AND actor_type = 'user' AND data ->> 'to' = actor_user_id::text
      GROUP BY ticket_id) a
WHERE a.ticket_id = t.id AND t.started_at IS NULL;

-- A workspace's own statuses. Each belongs to one state, which says what it means to counts,
-- SLAs, reports and integrations; its name and colour are the workspace's.
CREATE TABLE ticket_statuses (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    state        text NOT NULL CHECK (state IN ('new', 'in_progress', 'pending', 'on_hold', 'solved', 'closed')),
    name         text NOT NULL,
    color        text NOT NULL,
    position     int NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ticket_statuses_name_idx ON ticket_statuses (workspace_id, lower(name));

ALTER TABLE tickets ADD COLUMN custom_status_id uuid REFERENCES ticket_statuses(id) ON DELETE SET NULL;
CREATE INDEX tickets_custom_status_idx ON tickets (custom_status_id) WHERE custom_status_id IS NOT NULL;

-- Holds whatever writes a ticket (a person, an import, a merge, a job): a finished ticket is no
-- longer new, so one a customer writes back on is in progress; and a ticket that moves to
-- another state leaves the workspace's status it had in the old one.
CREATE FUNCTION ticket_state_kept() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.started_at IS NULL AND NEW.status IN ('solved', 'closed') THEN
        NEW.started_at := COALESCE(NEW.solved_at, now());
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.custom_status_id IS NOT NULL AND NEW.custom_status_id = OLD.custom_status_id
        AND (NEW.status <> OLD.status OR (NEW.status = 'open' AND (NEW.started_at IS NULL) <> (OLD.started_at IS NULL))) THEN
        NEW.custom_status_id := NULL;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER tickets_state_kept BEFORE INSERT OR UPDATE OF status, started_at ON tickets
FOR EACH ROW EXECUTE FUNCTION ticket_state_kept();

-- In progress is what Open was: it keeps the name and colour a workspace gave Open.
UPDATE workspaces SET settings = jsonb_set(settings, '{status_labels,in_progress}', settings #> '{status_labels,open}')
WHERE settings #> '{status_labels,open}' IS NOT NULL AND settings #> '{status_labels,in_progress}' IS NULL;
