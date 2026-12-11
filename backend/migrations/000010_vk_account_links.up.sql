CREATE TABLE vk_account_links (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    vk_user_id bigint NOT NULL CHECK (vk_user_id > 0),
    profile_url text NOT NULL,
    verification_hash bytea,
    verification_expires_at timestamptz NOT NULL,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    confirmed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (
        (confirmed_at IS NULL AND verification_hash IS NOT NULL)
        OR
        (confirmed_at IS NOT NULL AND verification_hash IS NULL)
    )
);

CREATE UNIQUE INDEX vk_account_links_one_pending_per_user_idx
    ON vk_account_links (user_id) WHERE confirmed_at IS NULL;

CREATE UNIQUE INDEX vk_account_links_one_confirmed_per_user_idx
    ON vk_account_links (user_id) WHERE confirmed_at IS NOT NULL;

CREATE UNIQUE INDEX vk_account_links_one_confirmed_vk_user_idx
    ON vk_account_links (vk_user_id) WHERE confirmed_at IS NOT NULL;

CREATE INDEX vk_account_links_pending_code_idx
    ON vk_account_links (verification_hash) WHERE confirmed_at IS NULL;
