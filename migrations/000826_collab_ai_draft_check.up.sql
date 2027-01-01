-- Why a person must check an AI draft before it goes out (contracts/collab.md "Check before
-- sending", GH#822): the AI client's own words, '' when it asked for no check.
ALTER TABLE collab_ai_drafts ADD COLUMN needs_check text NOT NULL DEFAULT '';
