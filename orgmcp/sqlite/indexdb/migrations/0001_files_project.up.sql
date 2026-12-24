-- Add files.project: basename of the working directory of the server
-- process that (re)indexed the file (the PROJECT column). Existing
-- rows get '' until they are next loaded/written and reindexed.
ALTER TABLE files ADD COLUMN project TEXT NOT NULL DEFAULT '';
