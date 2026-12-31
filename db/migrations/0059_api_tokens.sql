-- Long-lived, revocable API tokens for automation (bench harness, agent
-- monitoring) that must not expire on an interactive session TTL. The token's
-- plaintext is shown once at creation; only its SHA-256 hash (hex) is stored.
-- Independent of the password version: a password reset does NOT revoke these
-- (revoke explicitly, or let expires_at lapse). user_id references users(id)
-- without ON DELETE CASCADE so a deleted user does not silently drop its tokens.
CREATE TABLE IF NOT EXISTS api_tokens (
    id           BIGSERIAL PRIMARY KEY,
    name         TEXT NOT NULL
                 CONSTRAINT api_tokens_name_nonblank CHECK (btrim(name) <> '')
                 CONSTRAINT api_tokens_name_limit CHECK (length(name) <= 128),
    token_hash   TEXT NOT NULL UNIQUE,
    user_id      BIGINT NOT NULL REFERENCES users(id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    expires_at   TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_api_tokens_hash ON api_tokens(token_hash);
