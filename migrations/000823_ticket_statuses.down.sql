UPDATE workspaces SET settings = settings #- '{status_labels,new}' #- '{status_labels,in_progress}'
WHERE settings ? 'status_labels';
UPDATE views SET filters = filters - 'state' WHERE filters ? 'state';
DROP TRIGGER IF EXISTS tickets_state_kept ON tickets;
DROP FUNCTION IF EXISTS ticket_state_kept();
ALTER TABLE tickets DROP COLUMN custom_status_id;
DROP TABLE ticket_statuses;
ALTER TABLE tickets DROP COLUMN started_at;
