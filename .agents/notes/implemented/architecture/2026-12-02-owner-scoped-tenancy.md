# Agent Note: 按 owner_user_id 的租户隔离边界

Status: implemented

## Problem

节点、Mesh、OFC、Pages 与 Compute 最初用"线路分组"（`of_nodes.network_group`）作为可见性单位，而分组是一个自由字符串。`owner_user_id = 0` 的节点既表示"初始未归属"，又被当成共享组，于是：

- 任何未归属节点都默认与所有其他未归属节点组网，跨用户可见；
- Pages 交付清单、Compute 执行范围、OFC 代填候选都以分组为键，无法回答"这个资源属于谁"；
- 站点删除、区域标签删除、隧道写入各自检查归属，检查口径不一致。

## Decision

### 归属即主键

节点在创建时从已认证用户读取 `owner_user_id`。存量节点只在"有效管理员唯一"时自动确定归属，其余保持未归属并等待明确指定——**`owner_user_id = 0` 绝不作为共享组**。

Mesh 目录、拓扑计划、OFC 代填候选、预热租约、Pages 交付清单与读窗口、Compute 的固定/自动放置、拉取运行包、就绪副本查询、入口覆盖、同机与 Mesh 路由，全部以 `owner_user_id` 为范围。冷启动延迟推算的 `predictFromSimilarNode` 要求同 `owner_user_id` + 50 km 或同 ASN。

全局发现和旧版迁移都可能在管理员不唯一时留下未归属节点。一次性迁移无法处理之后的管理员变动。API 启动时复用 `identity.SingleActiveAdminID`，只在恰有一位启用的非系统管理员时补齐归属。查询节点或保存普通编辑都不表明认领意图。多管理员环境由目标管理员在列表中确认，`POST /api/v1/d/nodes/{id}/claim` 从登录会话取得目标账号，只用 `expected_username` 核对确认框所示账号，防止另一标签页切换登录后误认领。

自动回填和单节点认领都先按协议检查目标账号的 Tunnel 服务是否占用节点的 TCP 接入端口或 OFC 互联 UDP 端口，再以 `owner_user_id = 0` 为更新条件，只改归属列。并发认领不能覆盖先提交的结果。端口冲突时保留原配置，自动回填跳过该节点，手动认领返回冲突。节点继续用原令牌上报，后续心跳重读归属。

### 标签取代分组

`of_node_tags` 与 `of_node_tag_bindings` 承载普通（`kind = 'ordinary'`）与区域（`kind = 'region'`）两类标签，共用目录，标识符在所属用户内唯一。节点保存与标签替换在同一事务内完成，绑定前校验标签归属。Edge 可绑定多个区域标签，Compute 实例只能选一个执行区。

`of_nodes.network_group` 列与 `idx_of_nodes_ofc_group` 索引由迁移删除，重建 `(owner_user_id, node_id)` 部分索引。`of_dns_policies` 中的 `filters.network_groups` 剔除但保留其余字段与增量 `revision`；`ofc_policy` 移除 `fill_groups` / `backbone_links` / `http_groups`。

### 跨用户共享一律拒绝

Mesh、OFC 图谱、预热、代填、Pages 分发与源站授权、Compute 执行范围全部拒绝 `owner_user_id = 0` 互相可见。Tunnel 会话、Pages 源站读取、Compute 执行各自仍保留独立的资源授权校验——归属范围只决定"能看见谁"，不替代"能不能操作"。

### 主区域与子区域

主区域使用当前用户的全部有效监听节点，子区域按 `kind = 'region'` 标签筛选。站点入口可跨子区域通过同一用户的 Mesh 访问接入 Edge。能确定归属的存量隧道默认进入该用户主区域。

## Alternatives considered

**保留 `network_group` 作为可见性单位，只加归属校验**。改动最小，但分组是自由字符串且历史数据里大量为空，等于继续允许"空 = 共享"；而且同一城市内 `cn2-gia` / `cmi` / `bgp` 这类产品线路需要区分，字符串分组无法表达"一个节点属于多个维度"。

**用 `owner_user_id = 0` 表示公共节点池**。能支持"公共边缘节点服务所有用户"，但会让所有归属检查都多一个例外分支，且公共池里的 Pages/Compute 资源授权仍然需要独立判断——收益不足以抵消持续的特例成本。

**在查询层做过滤，不改表结构**。能避免迁移，但过滤条件会散落在每个查询里，漏一处就是跨用户泄露；把归属做成索引前缀并写进每个仓储入口，才有机械保证。

## Consequences

收益：跨用户可见性从"靠记得加 where"变成"索引与仓储入口强约束"；区域标签取代自由字符串后，同一节点可以同时属于产品线路与地理区域两个维度；存量数据的归属不确定时显式暴露而不是静默共享。

代价：每次 API 启动都要检查归属，无法自动处理的节点需由管理员确认；`ofc_policy` 中三个与分组相关的键被移除，依赖它们的自定义配置需要重配；标签目录与绑定表让"节点创建"从单表写入变成事务内的两次写入。

已知边界：未归属节点在回填前无法参与任何区域或 Mesh 协作；`internal/repository/openflare_compute_placement.go` 等历史路径在迁移期保留了 `NetworkGroup` 的非持久化编译兼容字段（`json:"-" gorm:"-"`），这部分残留需要随 Compute 侧清理一并删除。

验证时运行 `go test ./internal/apps/openflare/node -run 'TestRepairNodeOwners|TestClaimNode'`，核对管理员数量、端口冲突、凭证保留和 Mesh 可见性。

本次归属修复由 GPT-6.3 Astra 实现。主代理负责后端、接口与集成验证，协作代理核对租户边界、心跳路径并实现控制台交互。
