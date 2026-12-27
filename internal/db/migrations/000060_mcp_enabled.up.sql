-- mcp_enabled: whether the workspace accepts requests on the /mcp endpoint
-- (0 = off, 1 = on). Defaults to on.
ALTER TABLE workspaces
    ADD COLUMN mcp_enabled INTEGER NOT NULL DEFAULT 1;
