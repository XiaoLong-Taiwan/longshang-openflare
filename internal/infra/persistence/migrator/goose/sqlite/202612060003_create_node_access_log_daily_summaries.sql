-- +goose Up
CREATE TABLE of_node_access_log_daily_summaries (
    day_start       INTEGER NOT NULL,
    node_id         TEXT NOT NULL,
    remote_addr     TEXT NOT NULL,
    host            TEXT NOT NULL,
    status_code     INTEGER NOT NULL,
    region          TEXT NOT NULL,
    cache_status    TEXT NOT NULL,
    last_logged_at  DATETIME NOT NULL,
    request_count   INTEGER NOT NULL CHECK (typeof(request_count) = 'integer' AND request_count > 0),
    bytes_sent      INTEGER NOT NULL CHECK (typeof(bytes_sent) = 'integer' AND bytes_sent >= 0),
    request_length  INTEGER NOT NULL CHECK (typeof(request_length) = 'integer' AND request_length >= 0),
    PRIMARY KEY (day_start, node_id, remote_addr, host, status_code, region, cache_status)
) WITHOUT ROWID;

-- +goose Down
-- 已归档请求无法还原为原始明细。
DROP TABLE of_node_access_log_daily_summaries;
