-- +goose Up
-- Project rows provision identity only. No personal mapping is copied, and
-- no writer or runtime is enabled by this migration.
CREATE TABLE openmausbot_project_spaces (
    space_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id text NOT NULL UNIQUE REFERENCES projects(id) ON DELETE CASCADE,
    UNIQUE (space_id, project_id)
);
INSERT INTO openmausbot_project_spaces(project_id)
SELECT p.id FROM projects p JOIN project_members m
  ON m.project_id=p.id AND m.user_id=p.owner_id AND m.role='owner';

-- +goose StatementBegin
CREATE FUNCTION openmausbot_create_project_space() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO openmausbot_project_spaces(project_id) VALUES (NEW.id);
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER openmausbot_create_project_space AFTER INSERT ON projects
    FOR EACH ROW EXECUTE FUNCTION openmausbot_create_project_space();

-- Membership version can restart at 1 after leaving. Never use version alone
-- to decide whether an old operation can be reused.
CREATE TABLE openmausbot_project_memberships (
    project_id text NOT NULL,
    actor_id text NOT NULL,
    epoch uuid NOT NULL DEFAULT gen_random_uuid(),
    PRIMARY KEY (project_id, actor_id),
    FOREIGN KEY (project_id,actor_id) REFERENCES project_members(project_id,user_id) ON DELETE CASCADE
);
INSERT INTO openmausbot_project_memberships(project_id,actor_id)
SELECT project_id,user_id FROM project_members;

-- +goose StatementBegin
CREATE FUNCTION openmausbot_refresh_project_membership() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO openmausbot_project_memberships(project_id,actor_id) VALUES(NEW.project_id,NEW.user_id)
      ON CONFLICT (project_id,actor_id) DO UPDATE SET epoch=gen_random_uuid();
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER openmausbot_refresh_project_membership AFTER INSERT OR UPDATE OF role,version ON project_members
    FOR EACH ROW EXECUTE FUNCTION openmausbot_refresh_project_membership();
-- +goose StatementBegin
CREATE FUNCTION openmausbot_suspend_project_memberships() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE openmausbot_project_memberships SET epoch=gen_random_uuid() WHERE actor_id=NEW.id;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER openmausbot_suspend_project_memberships AFTER UPDATE OF status ON users
    FOR EACH ROW WHEN (OLD.status IS DISTINCT FROM NEW.status)
    EXECUTE FUNCTION openmausbot_suspend_project_memberships();

-- A supervisor supplies fresh per-instance identities after independent
-- isolation verification. Neither project membership nor a personal Bot
-- creates a lease. Historical generations are kept for reconciliation.
CREATE TABLE openmausbot_project_writers (
    space_id uuid NOT NULL REFERENCES openmausbot_project_spaces(space_id) ON DELETE RESTRICT,
    generation bigint NOT NULL CHECK (generation>0),
    instance_id uuid NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    retired_at timestamptz,
    PRIMARY KEY (space_id,generation)
);
CREATE UNIQUE INDEX openmausbot_project_writer_current ON openmausbot_project_writers(space_id) WHERE retired_at IS NULL;

CREATE TABLE openmausbot_project_threads (
    space_id uuid NOT NULL REFERENCES openmausbot_project_spaces(space_id) ON DELETE RESTRICT,
    bot_id text NOT NULL CHECK (bot_id ~ '^bot_[a-f0-9]{32}$'),
    conversation_id text NOT NULL CHECK (conversation_id ~ '^c[a-z0-9]{7}$'),
    model_id text NOT NULL CHECK (model_id ~ '^p[a-z0-9]{7}$'),
    upstream_bot_id text NOT NULL CHECK (upstream_bot_id ~ '^bot_[a-f0-9]{32}$'),
    upstream_thread_id text NOT NULL CHECK (upstream_thread_id ~ '^[A-Za-z0-9_-]{8,128}$'),
    retired_at timestamptz,
    PRIMARY KEY (space_id,bot_id,conversation_id),
    UNIQUE (space_id,conversation_id),
    UNIQUE (space_id,upstream_bot_id,upstream_thread_id)
);

-- Authorization records contain no submitted text, claims of execution,
-- provider credentials or personal model reservation.
CREATE TABLE openmausbot_project_calls (
    space_id uuid NOT NULL,
    project_id text NOT NULL,
    bot_id text NOT NULL,
    conversation_id text NOT NULL,
    actor_id text NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    actor_kind text NOT NULL CHECK (actor_kind IN ('client','session')),
    member_epoch uuid NOT NULL,
    generation bigint NOT NULL,
    request_key text NOT NULL CHECK (request_key ~ '^[A-Za-z0-9._~-]{8,128}$'),
    request_digest bytea NOT NULL CHECK (octet_length(request_digest)=32),
    call_id text NOT NULL,
    source text NOT NULL DEFAULT 'chat' CHECK (source='chat'),
    budget_version bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(space_id,actor_id,request_key),
    UNIQUE(project_id,call_id),
    FOREIGN KEY(space_id,project_id) REFERENCES openmausbot_project_spaces(space_id,project_id),
    FOREIGN KEY(space_id,generation) REFERENCES openmausbot_project_writers(space_id,generation),
    FOREIGN KEY(space_id,bot_id,conversation_id) REFERENCES openmausbot_project_threads(space_id,bot_id,conversation_id),
    FOREIGN KEY(project_id,budget_version) REFERENCES project_budgets(project_id,version),
    FOREIGN KEY(project_id,source,call_id) REFERENCES project_budget_ledger(project_id,source,call_id)
);

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT FROM openmausbot_project_writers) OR EXISTS (SELECT FROM openmausbot_project_threads) THEN
        RAISE EXCEPTION 'cannot discard project runtime identities or accounting history';
    END IF;
END $$;
-- +goose StatementEnd
DROP TABLE openmausbot_project_calls;
DROP TABLE openmausbot_project_threads;
DROP TABLE openmausbot_project_writers;
DROP TRIGGER openmausbot_suspend_project_memberships ON users;
DROP FUNCTION openmausbot_suspend_project_memberships();
DROP TRIGGER openmausbot_refresh_project_membership ON project_members;
DROP FUNCTION openmausbot_refresh_project_membership();
DROP TABLE openmausbot_project_memberships;
DROP TRIGGER openmausbot_create_project_space ON projects;
DROP FUNCTION openmausbot_create_project_space();
DROP TABLE openmausbot_project_spaces;
