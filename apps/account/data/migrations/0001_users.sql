-- Account service: durable ordinary-user identity and limit configuration.
-- Runtime counters, sessions, verification codes, wallet balance and quotas
-- are stored by their owning components according to docs/architecture.md.

CREATE TABLE users (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL,
    email text NOT NULL,
    password_hash text,
    status text NOT NULL,
    concurrency_limit integer NOT NULL,
    rpm_limit integer NOT NULL,
    invite_code text NOT NULL,
    inviter_id bigint,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT users_status_ck CHECK (status IN ('pending_activation', 'active', 'banned')),
    CONSTRAINT users_concurrency_limit_ck CHECK (concurrency_limit >= 0),
    CONSTRAINT users_rpm_limit_ck CHECK (rpm_limit >= 0),
    CONSTRAINT users_password_nonempty_ck CHECK (password_hash IS NULL OR password_hash <> ''),
    CONSTRAINT users_active_has_password_ck CHECK (status <> 'active' OR password_hash IS NOT NULL),
    CONSTRAINT users_inviter_not_self_ck CHECK (inviter_id IS NULL OR inviter_id <> id),
    CONSTRAINT users_inviter_fk FOREIGN KEY (inviter_id) REFERENCES users (id) ON DELETE RESTRICT,
    CONSTRAINT users_username_not_empty_ck CHECK (username <> ''),
    CONSTRAINT users_email_not_empty_ck CHECK (email <> ''),
    CONSTRAINT users_invite_code_not_empty_ck CHECK (invite_code <> '')
);

CREATE UNIQUE INDEX users_username_uq ON users (username);
CREATE UNIQUE INDEX users_email_ci_uq ON users (lower(email));
CREATE UNIQUE INDEX users_invite_code_uq ON users (invite_code);
