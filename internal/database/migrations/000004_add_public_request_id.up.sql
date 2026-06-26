-- A short numeric identifier is shown to users and operators instead of the
-- internal UUID. The UUID remains the relational primary key to avoid
-- breaking existing foreign keys in request_matches.
ALTER TABLE lost_requests
    ADD COLUMN IF NOT EXISTS public_id VARCHAR(10);

-- Existing records may predate the public number. Backfill them with unique
-- ten-digit numbers so the update is safe for an already created demo volume.
DO $$
DECLARE
    request_row RECORD;
    candidate TEXT;
BEGIN
    FOR request_row IN
        SELECT id FROM lost_requests WHERE public_id IS NULL OR public_id = ''
    LOOP
        LOOP
            candidate := (trunc(1000000000 + random() * 9000000000)::bigint)::text;
            EXIT WHEN NOT EXISTS (
                SELECT 1 FROM lost_requests WHERE public_id = candidate
            );
        END LOOP;

        UPDATE lost_requests
        SET public_id = candidate
        WHERE id = request_row.id;
    END LOOP;
END $$;

ALTER TABLE lost_requests
    ALTER COLUMN public_id SET NOT NULL;

ALTER TABLE lost_requests
    ADD CONSTRAINT chk_lost_requests_public_id_digits
    CHECK (public_id ~ '^[0-9]{5,10}$');

CREATE UNIQUE INDEX IF NOT EXISTS ux_lost_requests_public_id
    ON lost_requests (public_id);
