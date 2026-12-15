-- Viewing never implies write access. Only a group-specific grant can opt in.
ALTER TABLE account_pool_viewers ADD COLUMN IF NOT EXISTS can_add BOOLEAN NOT NULL DEFAULT FALSE
    CHECK (NOT can_add OR group_id IS NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS account_pool_viewers_one_writer
    ON account_pool_viewers (group_id) WHERE can_add;
