-- +goose Up
ALTER TABLE of_proxy_routes ADD COLUMN origin_timeouts_json TEXT NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE of_proxy_routes DROP COLUMN origin_timeouts_json;
