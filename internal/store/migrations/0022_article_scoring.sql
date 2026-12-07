-- Every source now uses article-level classification and the same two scores.
-- Historical components are unknown: retain article content and analysis
-- timestamps without inventing scores or scheduling a paid archive re-analysis.
ALTER TABLE sources DROP COLUMN categories;

ALTER TABLE articles
    ADD COLUMN relevance SMALLINT CHECK (relevance BETWEEN 0 AND 100),
    ADD COLUMN reading_value SMALLINT CHECK (reading_value BETWEEN 0 AND 100);

-- Replacing the old mixed-meaning score also drops its ranking index.
-- The generated value stays synchronized when components change, and a future
-- policy migration can recalculate priorities without calling a model.
ALTER TABLE articles DROP COLUMN score;
ALTER TABLE articles ADD COLUMN score SMALLINT GENERATED ALWAYS AS
    ((3 * relevance + 7 * reading_value + 5) / 10) STORED;
CREATE INDEX articles_ranking_idx
    ON articles (collected_at DESC, score DESC NULLS LAST);
