CREATE TABLE feeds.vehicle_sources (
    feed_id uuid PRIMARY KEY REFERENCES feeds.feeds (id) ON DELETE CASCADE,
    enabled boolean NOT NULL DEFAULT false,
    url text NOT NULL CHECK (length(url) BETWEEN 1 AND 2000),
    auth_kind text NOT NULL CHECK (auth_kind IN ('none', 'bearer', 'apiKey')),
    secret_ciphertext bytea,
    interval_seconds integer NOT NULL DEFAULT 30 CHECK (interval_seconds IN (15, 30, 60)),
    revision uuid NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((auth_kind = 'none' AND secret_ciphertext IS NULL) OR
           (auth_kind <> 'none' AND secret_ciphertext IS NOT NULL AND octet_length(secret_ciphertext) > 28))
);
