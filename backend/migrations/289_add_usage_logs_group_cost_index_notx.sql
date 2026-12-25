CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_group_created_cost
    ON usage_logs (group_id, created_at)
    INCLUDE (actual_cost);
