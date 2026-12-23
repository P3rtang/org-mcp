-- Add files.workspace_root: absolute workspace root that indexed this
-- file, alongside the human-facing project basename. This keeps
-- same-named workspaces distinguishable without another table.
ALTER TABLE files ADD COLUMN workspace_root TEXT NOT NULL DEFAULT '';
