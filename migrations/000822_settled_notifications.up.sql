-- A change to a ticket reads the notifications it settles (domain.SettleNotifications).
CREATE INDEX notifications_ticket_unread_idx ON notifications(ticket_id) WHERE read_at IS NULL;

-- Those settled before that: their ticket was deleted, solved, closed, marked spam, taken by
-- someone or answered after the notification was made.
UPDATE notifications n SET read_at = now() FROM tickets t
WHERE n.read_at IS NULL AND t.id = n.ticket_id AND t.workspace_id = n.workspace_id
  AND (t.deleted_at IS NOT NULL OR (n.type IN ('new_ticket', 'customer_replied') AND (
    t.status IN ('solved', 'closed') OR t.spam
    OR (t.assignee_id IS NOT NULL AND (n.type = 'new_ticket' OR t.assignee_id <> n.user_id))
    OR EXISTS (SELECT 1 FROM messages m WHERE m.workspace_id = n.workspace_id AND m.ticket_id = n.ticket_id
        AND m.kind = 'reply' AND m.direction = 'outbound' AND m.author_type IN ('user', 'api')
        AND m.deleted_at IS NULL AND m.created_at > n.created_at))));
