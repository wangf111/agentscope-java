-- +migrate Down
-- Revert only rows marked by 0113_backfill_staff_private_bots.up.sql.
DO $$
BEGIN
    IF to_regclass('rt.agents') IS NOT NULL
       AND EXISTS (
            SELECT 1 FROM information_schema.columns
             WHERE table_schema = 'rt' AND table_name = 'agents' AND column_name = 'labels'
       ) THEN
        UPDATE rt.agents
           SET labels = labels - 'plaza.visibility' - 'plaza.backfilled_private',
               updated_at = now()
         WHERE labels->>'plaza.backfilled_private' = 'true';
    END IF;
END $$;
