-- +migrate NoTransaction
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_automations_name_creator
    ON automations (tenant, namespace, COALESCE(created_by_ref, ''), name)
    WHERE archived_at IS NULL;
DROP INDEX CONCURRENTLY IF EXISTS idx_automations_name;
