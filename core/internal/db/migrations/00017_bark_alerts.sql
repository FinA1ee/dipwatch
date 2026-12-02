-- Bark push alerts for iPhone, and LLM calls that word alert messages
-- (kind 'notify') counted against the daily budget like the others.

-- +goose Up
ALTER TABLE app.users
    ADD COLUMN bark_key text NOT NULL DEFAULT ''; -- empty: no Bark alerts

ALTER TABLE app.agent_runs DROP CONSTRAINT agent_runs_kind_check;
ALTER TABLE app.agent_runs ADD CONSTRAINT agent_runs_kind_check
    CHECK (kind IN ('intent', 'match', 'browse', 'notify'));

-- +goose Down
DELETE FROM app.agent_runs WHERE kind = 'notify';
ALTER TABLE app.agent_runs DROP CONSTRAINT agent_runs_kind_check;
ALTER TABLE app.agent_runs ADD CONSTRAINT agent_runs_kind_check
    CHECK (kind IN ('intent', 'match', 'browse'));
ALTER TABLE app.users DROP COLUMN bark_key;
