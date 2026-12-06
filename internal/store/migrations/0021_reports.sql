CREATE TABLE reports (
    id BIGSERIAL PRIMARY KEY,
    group_key TEXT UNIQUE,
    origin TEXT NOT NULL CHECK (origin IN ('user','automatic')),
    stage TEXT NOT NULL,
    source_id BIGINT NOT NULL REFERENCES sources(id) ON DELETE RESTRICT,
    source_name TEXT NOT NULL,
    message_id BIGINT REFERENCES newsletter_messages(id) ON DELETE RESTRICT,
    raw_item_id BIGINT REFERENCES raw_items(id) ON DELETE RESTRICT,
    article_id BIGINT REFERENCES articles(id) ON DELETE RESTRICT,
    title TEXT NOT NULL DEFAULT '',
    explanation TEXT NOT NULL DEFAULT '',
    first_seen TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    last_seen TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    occurrences INTEGER NOT NULL DEFAULT 1 CHECK (occurrences > 0),
    recovered_at TIMESTAMPTZ,
    closed_at TIMESTAMPTZ
);
CREATE INDEX reports_review_idx ON reports(last_seen DESC, id DESC);
CREATE INDEX reports_source_idx ON reports(source_id);

CREATE TABLE report_events (
    id BIGSERIAL PRIMARY KEY,
    report_id BIGINT NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    kind TEXT NOT NULL CHECK (kind IN ('failure','recovery','user')),
    reason TEXT NOT NULL DEFAULT '',
    fallback TEXT NOT NULL DEFAULT '',
    classification TEXT NOT NULL DEFAULT '',
    evidence TEXT NOT NULL DEFAULT '',
    materials JSONB NOT NULL DEFAULT '[]'
);
CREATE INDEX report_events_report_idx ON report_events(report_id, id);
