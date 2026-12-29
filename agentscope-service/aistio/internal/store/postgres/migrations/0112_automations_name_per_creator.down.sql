-- +migrate NoTransaction
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_automations_name
    ON automations (tenant, namespace, name)
    WHERE archived_at IS NULL;
DROP INDEX CONCURRENTLY IF EXISTS idx_automations_name_creator;
