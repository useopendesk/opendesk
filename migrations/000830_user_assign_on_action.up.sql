-- Whether a person takes a ticket nobody has by answering it or changing its status
-- (contracts/api.md User.assign_on_action). The workspace's own setting has to allow it too.
ALTER TABLE users ADD COLUMN assign_on_action boolean NOT NULL DEFAULT true;
