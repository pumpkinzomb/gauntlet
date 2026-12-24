-- Split the connection settings out of llm_profiles: one llm_providers row is
-- shared by any number of model profiles.
--
-- The sealed values (api_key, proxy, custom_headers) are copied byte for byte.
-- Their AES-GCM additional data stays "llm_profiles.<column>" (db/secrets.go),
-- so nothing here needs the secret key.
--
-- Profiles share a provider only when the stored bytes of all six connection
-- columns are equal. Sealing is randomized, so two profiles holding the same key
-- separately get one provider each; repoint one and delete the other to merge.
-- Replay-safe: the data move only runs while llm_profiles still has format.
CREATE TABLE IF NOT EXISTS llm_providers (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT NOT NULL,
    -- Lower-cased, space-collapsed name; unique like companies.nkey.
    nkey           TEXT NOT NULL CONSTRAINT llm_providers_nkey_key UNIQUE,
    format         TEXT NOT NULL CONSTRAINT llm_providers_format_check
        CHECK (format IN ('openai','anthropic','openai-responses','ollama','bedrock-gateway')),
    base_url       TEXT NOT NULL DEFAULT '',
    proxy          TEXT NOT NULL DEFAULT '',
    api_key        TEXT NOT NULL DEFAULT '',
    api_key_hint   TEXT NOT NULL DEFAULT '',
    custom_headers TEXT NOT NULL DEFAULT '',
    user_agent     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
DROP TRIGGER IF EXISTS trg_llm_providers_upd ON llm_providers;
CREATE TRIGGER trg_llm_providers_upd BEFORE UPDATE ON llm_providers
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- One provider per distinct connection, named after its oldest profile.
DO $$
DECLARE
    r         RECORD;
    candidate TEXT;
    k         INTEGER;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema() AND table_name = 'llm_profiles' AND column_name = 'format'
    ) THEN
        RETURN;
    END IF;

    FOR r IN
        SELECT * FROM llm_profiles WHERE id IN (
            SELECT min(id) FROM llm_profiles
            GROUP BY format, COALESCE(base_url,''), COALESCE(proxy,''), COALESCE(api_key,''),
                     COALESCE(custom_headers,''), COALESCE(user_agent,''))
        ORDER BY id
    LOOP
        -- Profile names are unique only case-sensitively.
        candidate := r.name;
        k := 1;
        WHILE EXISTS (SELECT 1 FROM llm_providers
                      WHERE nkey = btrim(regexp_replace(lower(candidate), '\s+', ' ', 'g'))) LOOP
            k := k + 1;
            candidate := r.name || ' (' || k || ')';
        END LOOP;
        INSERT INTO llm_providers(name, nkey, format, base_url, proxy, api_key, api_key_hint, custom_headers, user_agent)
        VALUES (candidate, btrim(regexp_replace(lower(candidate), '\s+', ' ', 'g')), r.format,
                COALESCE(r.base_url,''), COALESCE(r.proxy,''), COALESCE(r.api_key,''), COALESCE(r.api_key_hint,''),
                COALESCE(r.custom_headers,''), COALESCE(r.user_agent,''));
    END LOOP;

    ALTER TABLE llm_profiles ADD COLUMN provider_id BIGINT;
    UPDATE llm_profiles p SET provider_id = (
        SELECT pr.id FROM llm_providers pr
        WHERE pr.format = p.format
          AND pr.base_url = COALESCE(p.base_url,'')
          AND pr.proxy = COALESCE(p.proxy,'')
          AND pr.api_key = COALESCE(p.api_key,'')
          AND pr.custom_headers = COALESCE(p.custom_headers,'')
          AND pr.user_agent = COALESCE(p.user_agent,'')
        ORDER BY pr.id LIMIT 1);
    ALTER TABLE llm_profiles ALTER COLUMN provider_id SET NOT NULL;
    ALTER TABLE llm_profiles ADD CONSTRAINT llm_profiles_provider_id_fkey
        FOREIGN KEY (provider_id) REFERENCES llm_providers(id) ON DELETE RESTRICT;

    ALTER TABLE llm_profiles
        DROP COLUMN format,
        DROP COLUMN base_url,
        DROP COLUMN proxy,
        DROP COLUMN api_key,
        DROP COLUMN api_key_hint,
        DROP COLUMN custom_headers,
        DROP COLUMN user_agent;
END $$;

CREATE INDEX IF NOT EXISTS idx_llm_profiles_provider ON llm_profiles(provider_id);
