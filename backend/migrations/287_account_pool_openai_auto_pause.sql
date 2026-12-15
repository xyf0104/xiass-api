-- Zero preserves the existing per-account/global policy for unconfigured pools.
ALTER TABLE account_pools ADD COLUMN IF NOT EXISTS openai_auto_pause_percent SMALLINT NOT NULL DEFAULT 0
    CHECK (openai_auto_pause_percent BETWEEN 0 AND 100);
