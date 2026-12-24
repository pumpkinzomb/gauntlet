-- How a finding's verification_status was reached: quote (captured traffic the
-- model chose), replay (the server reproduced the effect) or cors-header. Rows
-- from before replay existed are quote.
ALTER TABLE findings ADD COLUMN IF NOT EXISTS confirmation_method TEXT NOT NULL DEFAULT 'quote';
