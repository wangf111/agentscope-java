-- +migrate Up
-- Backfill existing staff-created (non-admin, non-bot_admin) Bots to private visibility without deleting any rows.
DO $$
BEGIN
    -- rt.agents may be absent or be a partial table without the runtime registry columns.
    -- Skip safely unless owner_type and labels both exist, so the migration stays incremental and idempotent.
    IF to_regclass('rt.agents') IS NOT NULL AND to_regclass('cp.users') IS NOT NULL
       AND EXISTS (
            SELECT 1 FROM information_schema.columns
             WHERE table_schema = 'rt' AND table_name = 'agents' AND column_name = 'owner_type'
       )
       AND EXISTS (
            SELECT 1 FROM information_schema.columns
             WHERE table_schema = 'rt' AND table_name = 'agents' AND column_name = 'labels'
       ) THEN
        IF to_regclass('cp.enterprise_user_roles') IS NOT NULL AND to_regclass('cp.agent_creator_meta') IS NOT NULL THEN
            UPDATE rt.agents a
               SET labels = COALESCE(a.labels, '{}'::jsonb)
                   || jsonb_build_object(
                        'plaza.visibility', 'private',
                        'plaza.owner_id', COALESCE(NULLIF(m.created_by, ''), a.owner_ref),
                        'plaza.backfilled_private', 'true'
                      ),
                   updated_at = now()
              FROM (
                    SELECT a2.id,
                           COALESCE(NULLIF(m2.created_by, ''), CASE WHEN a2.owner_type = 'human' THEN NULLIF(a2.owner_ref, '') END) AS creator_id
                      FROM rt.agents a2
                      LEFT JOIN cp.agent_creator_meta m2 ON m2.agent_id = a2.id::text
                     WHERE a2.archived_at IS NULL
                   ) sub
              LEFT JOIN cp.agent_creator_meta m ON m.agent_id = sub.id::text
             WHERE a.id = sub.id
               AND sub.creator_id IS NOT NULL
               AND COALESCE(a.labels->>'plaza.visibility', '') <> 'private'
               AND sub.creator_id NOT IN (
                     SELECT u.user_id FROM cp.users u WHERE u.roles_csv ILIKE '%admin%'
                     UNION
                     SELECT r.user_id FROM cp.enterprise_user_roles r WHERE r.role IN ('admin', 'bot_admin')
                   );
        END IF;
    END IF;
END $$;
