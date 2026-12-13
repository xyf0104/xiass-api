-- Read access is independent of API key membership. Deleting a group must
-- revoke its grants, never widen them to the whole pool.
CREATE TABLE IF NOT EXISTS account_pool_viewers (
    id BIGSERIAL PRIMARY KEY,
    pool_id BIGINT NOT NULL REFERENCES account_pools(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    group_id BIGINT REFERENCES groups(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS account_pool_viewers_scope_idx
    ON account_pool_viewers (pool_id, user_id, COALESCE(group_id, 0));
CREATE INDEX IF NOT EXISTS account_pool_viewers_user_idx ON account_pool_viewers (user_id);
