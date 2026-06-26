CREATE TABLE IF NOT EXISTS stations (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    line_name TEXT NOT NULL,
    latitude NUMERIC(9, 6),
    longitude NUMERIC(9, 6),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS found_items (
    id BIGSERIAL PRIMARY KEY,
    found_date DATE NOT NULL,
    station_id BIGINT NOT NULL REFERENCES stations(id),
    location TEXT NOT NULL,
    category TEXT NOT NULL,
    color TEXT NOT NULL,
    brand TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL,
    keywords TEXT[] NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'stored' CHECK (status IN ('stored', 'claimed', 'returned', 'archived')),
    image_url TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_found_items_station_date ON found_items (station_id, found_date DESC);
CREATE INDEX IF NOT EXISTS idx_found_items_status ON found_items (status);

CREATE TABLE IF NOT EXISTS lost_requests (
    id UUID PRIMARY KEY,
    description TEXT NOT NULL,
    lost_date DATE NOT NULL,
    station_id BIGINT NOT NULL REFERENCES stations(id),
    status TEXT NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'matched', 'reviewed', 'closed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_lost_requests_station_date ON lost_requests (station_id, lost_date DESC);
CREATE INDEX IF NOT EXISTS idx_lost_requests_created_at ON lost_requests (created_at DESC);

CREATE TABLE IF NOT EXISTS request_matches (
    request_id UUID NOT NULL REFERENCES lost_requests(id) ON DELETE CASCADE,
    item_id BIGINT NOT NULL REFERENCES found_items(id) ON DELETE CASCADE,
    rank SMALLINT NOT NULL CHECK (rank > 0),
    score SMALLINT NOT NULL CHECK (score BETWEEN 0 AND 100),
    confidence TEXT NOT NULL,
    reasons TEXT[] NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (request_id, item_id)
);

CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_found_items_updated_at ON found_items;
CREATE TRIGGER trg_found_items_updated_at
BEFORE UPDATE ON found_items
FOR EACH ROW EXECUTE FUNCTION set_updated_at();
