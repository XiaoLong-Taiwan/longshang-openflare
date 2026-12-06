-- +goose Up
ALTER TABLE of_pages_project_sources
    ADD COLUMN remote_network_policy VARCHAR(32) NOT NULL DEFAULT 'public'
    CHECK (remote_network_policy IN ('public', 'trusted_internal'));

-- +goose Down
ALTER TABLE of_pages_project_sources
    DROP COLUMN remote_network_policy;
