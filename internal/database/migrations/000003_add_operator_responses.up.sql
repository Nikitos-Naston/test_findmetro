-- An operator may publish a safe text answer for a user request. The answer
-- contains no found-item details and is visible to the user only by request ID.
ALTER TABLE lost_requests
    ADD COLUMN IF NOT EXISTS operator_response TEXT NOT NULL DEFAULT '';

ALTER TABLE lost_requests
    ADD COLUMN IF NOT EXISTS responded_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_lost_requests_status ON lost_requests (status);
