-- +goose Up
CREATE TABLE of_node_access_log_daily_summaries (
    day_start       BIGINT NOT NULL,
    node_id         VARCHAR(64) NOT NULL,
    remote_addr     VARCHAR(128) NOT NULL,
    host            VARCHAR(255) NOT NULL,
    status_code     INTEGER NOT NULL,
    region          VARCHAR(128) NOT NULL,
    cache_status    VARCHAR(64) NOT NULL,
    last_logged_at  TIMESTAMPTZ NOT NULL,
    request_count   BIGINT NOT NULL CHECK (request_count > 0),
    bytes_sent      BIGINT NOT NULL CHECK (bytes_sent >= 0),
    request_length  BIGINT NOT NULL CHECK (request_length >= 0),
    PRIMARY KEY (day_start, node_id, remote_addr, host, status_code, region, cache_status)
);

-- +goose Down
-- 已归档请求无法还原为原始明细。
DROP TABLE of_node_access_log_daily_summaries;
