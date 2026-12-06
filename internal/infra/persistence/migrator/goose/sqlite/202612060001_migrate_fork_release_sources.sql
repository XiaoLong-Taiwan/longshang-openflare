-- +goose Up
UPDATE w_system_configs
SET value = 'XiaoLong-Taiwan/longshang-openflare', updated_at = CURRENT_TIMESTAMP
WHERE (key IN ('update_upstream_repository', 'agent_update_repo', 'tunnel_update_repo', 'smartdns_update_repo')
       AND value = 'Rain-kl/OpenFlare')
   OR (key = 'update_upstream_repository' AND value = 'Rain-kl/Wavelet');

UPDATE w_system_configs
SET value = 'OpenFlare-NetIntel/1.0 (+https://github.com/XiaoLong-Taiwan/longshang-openflare)', updated_at = CURRENT_TIMESTAMP
WHERE key = 'netintel_bgptools_user_agent'
  AND value = 'OpenFlare-NetIntel/1.0 (+https://github.com/Rain-kl/OpenFlare)';

-- +goose Down
-- 無法區分遷移後的預設值與管理者自行設定的相同值，回滾時保留現有設定。
SELECT 1;
