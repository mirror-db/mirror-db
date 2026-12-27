# Relay 遥测

## 目标

给 relay 一个固定的对外指标接口：用一次 scrape 就能看出缓存是否在起作用、本地答案为什么被放弃、上游搬了多少字节、存储还剩多少空间以及 prefetch 是否真的在刷新。指标是公开契约——名字、标签取值和计数口径都要稳定到可以写进 dashboard 与告警。

## 非目标

- 不做 OTLP 推送、不接 tracing、不引入 Go/process collector，也不替换全局 MeterProvider。
- 不做外部指标存储、告警规则或展示面板；仓库只提供端点。
- 不新增监听端口，也不引入第二套 TLS 配置。
- 不在本里程碑细分 Range、流式转码或对象存储 alias 内部行为。
- 不改 manifest、policy 或 `X-MDB-Relay` 语义；遥测只观察，不参与任何代理决策。

## 接口与鉴权

- 固定 `GET|HEAD /.mirror-relay/metrics`，由 OTel Prometheus exporter 输出标准 Prometheus 文本，供 Prometheus/VictoriaMetrics 直接抓取；`HEAD` 与 `GET` 同一响应头，无 body。
- 使用独立长期 Bearer token（`metrics.token` / `METRICS_TOKEN`），与 `secret.key`、控制面 JWT 分离，可独立轮换。
- 整个 `/.mirror-relay` 根由 relay 本地保留：已注册端点（`cert-pack`、`mirrors`、`pool`、`active`、`active/fail`、`metrics`）保持各自鉴权；精确根、尾斜杠、双斜杠、更深路径和大小写变体都由 relay 本地返回 `404`，绝不携带 `Authorization` 转发上游。token 为空白时精确 metrics 路径也返回 `404`；配置 token 后只有精确路径参与鉴权/scrape。
- token 不匹配或缺失返回 `401`，比较为常量时间，响应体不含任何指标内容；非 `GET`/`HEAD` 返回 `405`。
- 该端点与控制面 `/.mirror-relay/*` 一样不走镜像路由；它自身的请求不计入任何请求/字节指标，其 `/` 子树也不会带着 `Authorization` 落入上游代理。
- 独立 `MeterProvider` + Prometheus exporter，不读写全局 provider。全程只有一个监听端口。

## 指标清单

OTel 名称是代码里的名字；抓取名由 exporter 按标准后缀规则显式转换：counter 加 `_total`，以秒计的 histogram/gauge 加 `_seconds`（histogram 并展开 `_bucket`/`_sum`/`_count`），gauge 保持其余名称。名称里已带 `.bytes` 的字节量不重复追加字节单位。契约测试断言最终抓取名，不只断言代码常量。当前固定清单为 **19 个 instrument family**。

| OTel 名称 | 抓取名 | 类型 | 标签 | 含义 |
|---|---|---|---|---|
| `relay.requests` | `relay_requests_total` | counter | `mirror`, `outcome` | 已解析 mirror 的客户端请求数，按结果分类 |
| `relay.response.bytes` | `relay_response_bytes_total` | counter | `mirror`, `outcome` | 客户端实际收到的响应 body 字节 |
| `relay.request.duration` | `relay_request_duration_seconds` | histogram | `mirror` | 单次请求从接收到 handler 结束的时长，不叠加 outcome |
| `relay.upstream.bytes` | `relay_upstream_bytes_total` | counter | `mirror`, `source`（`source=manifest` 时省略 `mirror`） | 从上游读到的 body 字节，按取数来源分开 |
| `relay.upstream.stalls` | `relay_upstream_stalls_total` | counter | `reason`（仅 `read_idle` / `low_progress`） | body watchdog 中止的上游 body，每个 body 只记一次 |
| `relay.active.oldest.age` | `relay_active_oldest_age_seconds` | gauge | — | `byKey` 中最老可 Acquire、未完成 active assembly 从 `Entry.created` 起算的年龄 |
| `relay.cache.fallback` | `relay_cache_fallback_total` | counter | `mirror`, `reason` | 回退事件数：一次请求可有多个不同 reason |
| `relay.storage.objects` | `relay_storage_objects` | gauge | — | 存储中 body 记录数（按真实 SHA-256，一个 body 一条） |
| `relay.storage.variants` | `relay_storage_variants` | gauge | — | 已存 URL variant 记录数 |
| `relay.storage.bytes` | `relay_storage_bytes` | gauge | — | 存储占用的逻辑 body 字节总量（LRU 记账口径） |
| `relay.storage.capacity` | `relay_storage_capacity_bytes` | gauge | — | LRU 预算，即 `cache.max_size`，不是磁盘容量 |
| `relay.storage.evictions` | `relay_storage_evictions_total` | counter | — | 容量 LRU 驱逐次数 |
| `relay.storage.evicted.bytes` | `relay_storage_evicted_bytes_total` | counter | — | 容量 LRU 驱逐的逻辑字节权重 |
| `relay.prefetch.leases` | `relay_prefetch_leases` | gauge | — | 未过期的 lease 数 |
| `relay.prefetch.running` | `relay_prefetch_running` | gauge | — | 当前正在执行的刷新数 |
| `relay.prefetch.backoff` | `relay_prefetch_backoff` | gauge | — | 当前处于退避中的任务数 |
| `relay.prefetch.runs` | `relay_prefetch_runs_total` | counter | `kind`, `result` | 后台刷新次数与结果 |
| `relay.prefetch.refusals` | `relay_prefetch_refusals_total` | counter | `kind` | 因 lease 容量已满而未建立的刷新需求 |
| `relay.prefetch.run.duration` | `relay_prefetch_run_duration_seconds` | histogram | `kind` | 单次刷新耗时，不含排队等待 |

Histogram bucket：

- `relay_request_duration_seconds`：`.01 .05 .1 .25 .5 1 2.5 5 10 30 60 120`。
- `relay_prefetch_run_duration_seconds`：`.1 .5 1 2.5 5 10 30 60`。

Resource 与 exporter 元数据：

- `target_info` 保留，`service.name=mirror-relay`；`debug.ReadBuildInfo` 可得时填 `service.version`，不可得时省略该属性，不影响抓取。
- 丢弃 scope 信息（`WithoutScopeInfo`），不输出 `otel_scope_info` 一类的额外序列。
- 不输出任何以 URL、digest、variant、host、客户端地址、`ETag` 或错误文本为标签的序列。

## 请求结果（outcome）

只统计**已解析到 mirror** 的客户端请求，方法不限：非 `GET`/`HEAD` 计入 `bypass`，不是遗漏。内部端点（`/api`、`/keys`、`/scripts`、`/speedtest`、`/hash-content`、`/.mirror-relay/*`）、`/relaytest`、未解析路径与 metrics 自身都不计入。

| outcome | 含义 |
|---|---|
| `hit` | 全程由本地已存状态回答，未发起上游请求（含本地回答的条件请求与 Range） |
| `predicted` | 按新鲜 APT 索引声明的摘要，从存储直接交付 |
| `revalidated_304` | 本地条目需重验，上游 `304`，继续交付本地 body |
| `revalidated_200` | 重验得到 `200`，按新响应交付；是否落库不拆进 outcome |
| `miss_stored` | 回源交付，且 body 发布进存储**并且**其 URL variant 已写入（不可变装配由 owner 完成、所有等待者共享同一结论） |
| `miss_unstored` | 回源交付，但 body 未进入存储（含客户端 `no-store`、不可存响应、发布被拒或失败） |
| `bypass` | 策略判为 `passthrough`、缓存未启用（`CACHE_DIR` 为空）或请求方法不适用（非 `GET`/`HEAD`），从未进入缓存链路 |
| `error` | 没有可用响应，含 relay 自己产生的 `502` |

口径：

- 上游 `404`/`5xx` 是响应，按上面的交付结果归类（通常是 `miss_unstored`），不是 `error`。
- `no-store`（客户端的或响应的）归 `miss_unstored`，不是 `bypass`：缓存确实被尝试过，只是不允许写入。
- `revalidated_200` 不区分是否入库；落库结论由存储侧指标与 `miss_stored` 表达。
- `miss_stored`/`miss_unstored` 在后台发布任务得出结论后才记账；不可变装配的结论是 owner 的 publication **加** URL variant 写入，所有等待同一装配的请求（包括 seed 了但没拿到 commit 的那个）共享同一结论，因此 `miss_stored` 不会对应一个没有 variant 的 body。客户端的字节与时长在 handler 结束时冻结，客户端从不等待存储。
- `hit`、`bypass`、`error` 在 handler 结束前即可记账。
- 每个请求只产生一个 outcome 样本，`sum(relay_requests_total)` 恒等于请求数。

## 缓存回退（reason）

`relay.cache.fallback` 记录“本来可以本地回答、实际却回源”的**回退事件**。按事件计数，不按请求去重：同一次请求可以因不同原因回退多次，每次各贡献一个样本。

| reason | 含义 |
|---|---|
| `storage_error` | 本地状态可用但存储读取或元数据解析出错，回退上游 |
| `body_missing` | 元数据在，body 已不在（本地被驱逐或共享存储明确缺失） |
| `coding_unacceptable` | 已存编码无法满足请求的 `Accept-Encoding`，且禁止或无法转码 |
| `range_transcode` | 需要转码才能满足的命中收到 `Range`，改为回源 |
| `ambiguous_variant` | 同一 URL 下多条记录同时匹配，按歧义回源重验 |
| `prediction_failed` | 哈希预判失败（body 缺失、大小不符或索引过期），转普通回源 |
| `active_refused` | 不可变装配自身的准入拒绝（容量、磁盘水位、关闭、大小未知或超预算、无法表示的 Range），按普通链路交付同一响应 |
| `active_failed` | 装配在**开始交付之前**失败（adapter 无法建立、读取未产生任何响应），回退；已开始交付后中断不算回退 |

`active_failed` 的端到端触发目前未知：能进入装配的响应已通过 adapter 的拒绝条件，因此没有集成用例声明覆盖；计数路径本身有单条测试。

不是回退：`passthrough`、客户端 `no-store`/`no-cache` 等主动绕过，完全没有本地候选的冷 MISS，以及普通响应禁存事实（`no-store`、`private`、`Vary`、不可解码或非 identity 编码、`Content-Range`）——它们分别属于 `bypass`、`miss_unstored` 与普通 miss。

## 字节、时长与来源

- 客户端字节 = `ResponseWriter` 实际接受的字节（`Write`/`ReadFrom` 返回的 `n`），不是 `Content-Length`，不含响应头。
- 上游字节 = 上游响应 body 实际读出的字节（`Body.Read` 返回的 `n`），不含请求头与响应头。
- 没有长度可推断时记 0，不做估算。
- 请求时长到 handler 结束为止，客户端慢读计入；它衡量客户端等待时间，不是 relay 的 CPU 时间。
- `connection` 被 hijack（协议升级、L4 转发）后该连接不再作为镜像流量统计。
- 后台 prefetch 产生的上游字节只进 `relay.upstream.bytes`，永不计入客户端字节。
- `source` 区分这次上游传输由哪类工作发起：前台透传回源、缓存链路回源（MISS 与重验）、后台 prefetch、manifest 同步。manifest 同步没有 mirror 归属，因此不带 `mirror` 标签。

## Upstream stall 与 active age

- `relay.upstream.stalls` 只在 body watchdog 的唯一状态迁移处计数；active/tiered、普通缓存与客户端读取层不重复记。`read_idle` 是实际 pending `Body.Read` 超过读空闲阈值，`low_progress` 只累计 pending Read 的时长，所有读与读之间的下游间隔都暂停且不计时；累计达到完整窗口仍低于字节阈值才判 stall。客户端主动 Close/cancel、短至 1s 或长至数分钟的 ResponseWriter 背压都不是 stall。
- `reason` 是封闭枚举；其他值直接丢弃，不生成样本。URL、key、digest、上游 IP、客户端地址和错误文本永远不作为标签。
- `relay.active.oldest.age` 每次 scrape 只读 active manager 内存快照，取 `byKey` 中仍可 Acquire 的未完成 entry 的 `created` 年龄最大值，不使用 `StalledTime`，不包含 published/failed 但尚有 reader 的残留 entry，也不读取 scratch、bbolt、响应头或对象存储。没有 manager/entry 时 family 仍存在且值为 0；provider panic 同样隔离为 0。

## 存储与 prefetch 状态

- 存储 gauge 在 scrape 时从内存快照读取：不读 bbolt、不发对象存储请求、不扫描目录，也不执行启动 reconcile。
- `variants` 在启动初始化后由写路径维护；`objects`/`bytes` 与 LRU 记账同源；`capacity` 只取 `cache.max_size`。
- `evictions`/`evicted.bytes` 只统计容量 LRU 回收：显式 `Delete`、`relay prune` 与启动 reconcile 都不计入，避免把运维动作或重启修复当成容量压力。
- Prefetch gauge 只在 scheduler 自己的锁内读取内存表：`leases` 是未过期 lease 数，`running` 是当前执行数，`backoff` 是处于退避的任务数，均不等于历史累计。
- `runs` 的 `kind` 固定为 `normal`（普通资源）与 `apt`（APT 元数据索引聚合任务）。`result` 固定为：
  - `success`：刷新得到 `200` 并完成替换或写入；
  - `not_modified`：刷新得到 `304`，只延长元数据新鲜度；
  - `not_found`：刷新得到 `404`/`410`，条目被删除；
  - `no_next`：刷新完成但响应不再给出下一次刷新时间，任务不再排期；
  - `error`：请求失败或结果不可用（含按退避重试的其他状态）。
- `refusals` 的 `kind` 与 `runs` 同集合，只表示 lease 表已满而未建立需求，不代表已经发起过上游请求。
- 刷新耗时从请求发出算到该次响应处理结束，不含等待并发槽位的排队时间。

## 生命周期与故障隔离

- Counter 只在本进程累计，重启归零，不持久化、不写存储、不写共享桶。
- Gauge 在每次 scrape 时重新读取内存状态；不对外部存储做补偿性查询。
- 采集失败只让本次 scrape 失败：不改变任何请求状态码、body 或缓存行为；端点关闭时同理。
- 遥测开关与 scrape 结果不影响代理、缓存、prefetch 或 S3 alias 的既有语义。
- 响应包装保留 `Flush`、`Hijack`、`ReadFrom`、`Unwrap`，流式交付、Range、协议升级与客户端中断的行为不因计数而改变。

## 验收

1. 契约测试抓取端点正文，断言上表每个指标族的最终抓取名、类型与标签集合；`target_info` 存在且 `service.name=mirror-relay`，不出现 scope 信息序列。
2. 鉴权矩阵：token 空白时该路径本地 `404` 且不转发上游；错误或缺失 token 返回 `401` 且响应不含指标；`HEAD` 与 `GET` 同头无 body；`POST` 等返回 `405`。
3. `hit`、`predicted`、`revalidated_304`、`revalidated_200`、`miss_stored`、`miss_unstored`、`bypass`、`error` 各由一次确定请求产生，且每次请求只增加一个 outcome 样本。
4. 上游 `500` 与上游 `404` 都不进 `error`；本地构造的 `502` 进 `error`。
5. `no-store` 响应与客户端 `no-store` 都记 `miss_unstored`，不记 `bypass`；`passthrough` 记 `bypass`。
6. 用已知大小 body 校验客户端字节与上游字节：二者等于实际搬运量，不含头；`Content-Length` 与实际写入不一致时不产生推断值。
7. 客户端在 body 中途断开时，客户端字节等于已写入的字节数；handler 仍结束，时长与 outcome 照常记账。
8. 慢客户端读完整个 body 后，`relay_request_duration_seconds` 反映客户端等待时间，而不是 relay 写完缓冲的时间。
9. `miss_stored`/`miss_unstored` 在发布任务结束后出现；客户端返回不等待存储，且不会在等待期间重复计数。
10. 内部端点、`/relaytest`、未解析路径与 metrics 自身请求都不改变 `relay.requests` 与两个字节 family。
11. 后台 prefetch 刷新只增加 `relay.upstream.bytes`，不增加客户端字节与请求数；`runs`/`refusals` 的 `kind`、`result` 取值与真实分支一致。
12. 容量 LRU 回收增加 `evictions`/`evicted.bytes`；`Delete`、`relay prune` 与启动 reconcile 不增加。
13. scrape 期间不产生存储 I/O 与目录扫描（以计数型 fake backend 或注入钩子断言），prefetch 数字在 scheduler 锁内读取。
14. 重启后所有 counter 归零、gauge 反映新进程状态；持久化文件与共享桶都不出现遥测数据。
15. 流式交付、Range、协议升级与客户端中断的字节与状态码不因响应包装改变；`Flush`/`Hijack`/`ReadFrom`/`Unwrap` 仍可用。
16. 完整 Go `-race`、`vet`、`build` 与 `go mod tidy` 通过。
17. 故障注入覆盖响应头后完全卡住、连续一字节滴流、正常慢流、ResponseWriter 背压、客户端取消与 Close；stall counter 每 body 只增加一次且 reason 严格封闭，普通路径不写缓存，active entry 立即不可重新加入且不发布不完整 body。
18. active age 从 `created` 计算；max age 即使有引用也会受控 abort，等待者醒来而 scratch 等引用释放；snapshot provider panic 时 gauge family 存在且为 0，scrape 不做 I/O。

## 状态

ADR 0020 的 17 项契约已完成（2026-12-01）；ADR 0022 在代码与测试中扩展到 19 项并加入 upstream stall / active age（2026-12-27）。未声明部署验证。决策见 [ADR 0020](../adr/0020-relay-telemetry.md) 与 [ADR 0022](../adr/0022-upstream-body-liveness-and-failure-isolation.md)。
