ALTER TABLE submissions
    ADD COLUMN review_status INTEGER NOT NULL DEFAULT 1
    CHECK (review_status IN (1, 2, 3));