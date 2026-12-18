-- What the instance's OCR program read in a picture a visitor sent the chat agent
-- (contracts/agent.md "Pictures"), so each picture is read once. text is tidied, with card
-- numbers masked; readable is false when nothing could be read. A row goes with its attachment.
CREATE TABLE ai_picture_readings (
    attachment_id uuid PRIMARY KEY REFERENCES attachments(id) ON DELETE CASCADE,
    workspace_id  uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    text          text NOT NULL DEFAULT '',
    readable      boolean NOT NULL DEFAULT true,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ai_picture_readings_workspace_idx ON ai_picture_readings (workspace_id);
