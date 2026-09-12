-- +goose Up
ALTER TABLE scheduled_jobs ADD COLUMN lease_token TEXT;
ALTER TABLE scheduled_jobs ADD COLUMN lease_until INTEGER;
ALTER TABLE scheduled_jobs ADD COLUMN notification_ready INTEGER NOT NULL DEFAULT 0 CHECK(notification_ready IN (0,1));
CREATE INDEX idx_jobs_lease ON scheduled_jobs(status,lease_until);

-- +goose Down
DROP INDEX idx_jobs_lease;
ALTER TABLE scheduled_jobs DROP COLUMN notification_ready;
ALTER TABLE scheduled_jobs DROP COLUMN lease_until;
ALTER TABLE scheduled_jobs DROP COLUMN lease_token;
