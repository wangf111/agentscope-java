-- +migrate Up
-- Numbered migration for A2A bot delegation columns and cp.bot_delegation_artifacts.
-- Guarded with dependency checks (like 0113) and IF NOT EXISTS so it is safe on both
-- empty runtime-only databases and live-structure databases, and compatible with startup DDL.
DO $$
BEGIN
    IF to_regclass('cp.bot_delegation_steps') IS NOT NULL THEN
        ALTER TABLE cp.bot_delegation_steps
            ADD COLUMN IF NOT EXISTS a2a_task_id TEXT NOT NULL DEFAULT '';
        ALTER TABLE cp.bot_delegation_steps
            ADD COLUMN IF NOT EXISTS a2a_context_id TEXT NOT NULL DEFAULT '';
    END IF;

    IF to_regclass('cp.bot_delegations') IS NOT NULL
       AND to_regclass('cp.bot_delegation_steps') IS NOT NULL THEN
        CREATE TABLE IF NOT EXISTS cp.bot_delegation_artifacts (
            id              TEXT PRIMARY KEY,
            delegation_id   TEXT NOT NULL REFERENCES cp.bot_delegations(id) ON DELETE CASCADE,
            step_id         TEXT NOT NULL REFERENCES cp.bot_delegation_steps(id) ON DELETE CASCADE,
            chain_id        TEXT NOT NULL DEFAULT '',
            filename        TEXT NOT NULL,
            rel_path        TEXT NOT NULL,
            content_type    TEXT NOT NULL DEFAULT 'application/octet-stream',
            size_bytes      BIGINT NOT NULL DEFAULT 0,
            sha256          TEXT NOT NULL DEFAULT '',
            content_base64  TEXT NOT NULL DEFAULT '',
            created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
        );
        CREATE INDEX IF NOT EXISTS idx_bot_delegation_artifacts_delegation
            ON cp.bot_delegation_artifacts (delegation_id, created_at);
        CREATE INDEX IF NOT EXISTS idx_bot_delegation_artifacts_chain
            ON cp.bot_delegation_artifacts (chain_id, created_at);
    END IF;
END $$;
