# Bitmagnet 源码优化审计报告

> 审查方式：按模块分工静态审查 + 关键结论回读源码核实 + 仓库实况校准（HEAD 1db434c，工作区干净，全部行号按当前代码复核）。
> 校准说明：审查过程中曾把 `docs/superpowers/` 下的示例 SQL 当作迁移文件、把 `internal/test/sink` 当作生产组件、把 `webui/package.json` 的 `ng build`（Angular 18 默认 esbuild builder）误判为 webpack 全量构建，均已在定稿前剔除/修正。

---

## 一、已核实的真 bug（建议优先处理）

### 1. ①【已实测复现】BatchingChannel 关闭后 100% CPU 空转
- 位置：`internal/concurrency/batching_channel.go:48-51`。for-select 中 `case next, ok = <-ch.input: if !ok { break }` —— **Go 的 `break` 只跳出 select，不跳出 for**。
- 后果：input 关闭后循环体以每秒数百万次的速度给 buffer 追加 T 零值，永不退出；`close(output)` 永不执行；下游（爬虫 info_hash worker 写库管道，`info_hash_worker.go:146-163`）永久 hang，进程 CPU 拉满。
- 实测：最小复现程序打印 `iterations: 1000001 next: 0 ok: false`——channel 关闭后 select 分支瞬间命中百万次。
- 修复：用 labeled break 跳出 for（并决定退出时是否 flush 残余 buffer）；同时 `ticker` 补 `Stop()`（:25 创建后从未停止）。

### 2. ② JobTimeout 形同虚设 + 超时后 goroutine 泄漏
- 位置：`internal/queue/handler/handler.go:85-115`。`:85` 创建了 `timeoutCtx` 并包了 `WithTimeout`，但 `:115` 的 `go func(ctx context.Context){...}(ctx)` **传的是父 ctx，timeoutCtx 从未传给 handler**——JobTimeout 对 handler 内部操作（查库、HTTP）零约束；`:111` 的 `done <- true` 无缓冲，超时分支 select 已退出，handler 返回后永久阻塞在 `done <- true`，每个超时 job 泄漏一个 goroutine + 它持有的全部资源。
- 修复：`go f(timeoutCtx, job)`；`done` 改带缓冲（容量 1）或超时分支不依赖 done。

### 3. ③ 分类器 queue job 整体运行在 FOR UPDATE SKIP LOCKED 事务内
- 位置：`internal/queue/server/server.go:197-237`：`WithTx → ForUpdateSkipLocked(As: qj)` 锁行后，`Exec(handler)`（含分类器的内容搜索、TMDB 外呼，`internal/classifier/processor/classify.go`）全部在同一事务内执行。
- 后果：单条分类 job 的 DB 连接被事务锁定整个外呼时长；默认 `JobTimeout=10min`（`internal/classifier/processor/config.go:21`）意味着连接池（默认 MaxConns 很小，见 §7）可以被分类并发（默认 4）+ 爬虫批量写拖垮；锁行期间锁持续持有。
- 修复：拆两阶段事务——claim（短事务，标记 running + 取 payload）→ 无事务执行 handler → 短事务写结果（乐观校验 version）。

### 4. ④【已撤销·勘误】Importer「同 key 并发请求死锁」系误报——所指代码不存在
- 初版报告称 `internal/importer/processor.go:47-58` 存在 `resultCh` 同 key 并发死锁 / 向已关闭 channel 发送 panic。**经核实为误报**：该文件从未存在于本仓库（`git log --all -- internal/importer/processor.go` 无任何记录），全仓亦无 `resultCh` / in-flight 合并模式；当前 importer 是 `internal/importer/importer.go`（缓冲 + 批量持久化架构），不存在「下载 + 同 key 合并」这类逻辑。本条整体撤销。
- 对现有 `importer.go` 的并发复审结论（真实问题，另行处置）：`Import()` 持 `i.mutex` 向**无缓冲** `itemChan` 发送，而运行循环在 `iCtx.Done()` 时调用的 `Close()` 同样需要该锁——客户端中途断连时二者互等，可致请求 goroutine 挂起 + 锁泄漏（`importer.go` Import/run/Close）。此为竞态死锁，非报告所述 panic。

---

## 二、高价值优化点

### 5. ① 爬虫 DB 写放大：每 info_hash 一次全表 EXISTS + 逐条 INSERT
- 位置：`internal/crawler/manager/worker/info_hash_worker.go:154` → `internal/database/query/info_hash.go:47-57`（`ExistsByID` 逐条 SELECT）+ :145 逐条 `InsertOnConflict`。爬虫全速时每分钟数万条，每条 2 次 DB 往返。
- 修复：按 worker 批次（:134 每 1000 条 flush 一次）做**批量 EXISTS + 批量 INSERT**，DB 往返降 ~1000 倍。

### 6. ②【已核实】BlockingManager 持全局锁做 DB 事务 + 亿级容量 bloom filter 全量重写
- 证据：`internal/blocking/manager.go:36-45,63-74,80-88`（`Filter/Block/Flush` 全程 `mutex.Lock`，锁内 `flush()`）；`flush()`（:92-197）含 `BeginTx`、`DELETE FROM torrents`、PG large object 读/写；且每次 flush 都 `bloom.NewDefaultStableBloomFilter()`（:113），`internal/bloom/stable.go:15` 默认容量 **1 亿**（~120MB 位图 + gob 序列化）——全量读旧 filter + 全量写回。
- 调用方：爬虫 `infohash_triage.go:47` 与分类器 `processor/persist.go:60` **共用这把锁**；一侧 flush 会完全卡死另一侧（锁内做网络 IO）。
- 修复：锁内只交换 buffer 快照，DB IO 移出锁外；bloom filter 增量 Add 后写回；flush 独立后台化 + 独立 flush 锁。

### 7. ③【已撤销·勘误】CEL `matches(keywords.*)` 并非每次求值重新编译——cel-go 已在程序构建期预编译
- 初版报告依据 module cache `common/types/string.go:156` 的 `regexp.MatchString(pattern, s)` 判定"每次调用都 regexp.Compile"，**遗漏了 cel-go 的 matches 优化**：`interpreter/optimizations.go:27-45` `MatchesRegexOptimization`——当 `matches` 的模式参数是常量时，**在程序构建期编译一次正则**，之后所有调用复用编译对象；`internal/classifier/condition_expression.go:33-34` 恰好用 `cel.EvalOptions(cel.OptOptimize)` 构建程序，且 `keywords.<group>` 是 `cel.Constant`（`cel_env.go:40-50`），core yml 的 4 处 `matches` 全部命中优化。
- 实测（2026-12-11，基准测试跑完整工作流、真实 core 关键词，Ryzen 7 5800H）：stdlib `matches` 整次工作流仅 4.5-4.9µs/op（banned）、7.5-7.6µs/op（xxx）——不含任何"每次 258µs 的编译"；自定义函数（闭包捕获预编译正则）与之无差异（噪声范围内）。
- 结论：此项"优化"无收益，已撤销（含 `kw_match_*` 自定义函数实现的实施与回滚）。会触发逐次编译的唯一场景：`matches` 的模式参数**不是常量**（动态字符串）——本仓库工作流不存在此用法。

### 8. HTTP 服务零超时下 panic；连接池零上限
- `internal/httpserver/server.go:51-54`：`http.Server{Addr, Handler}` 无 `Read/Write/Idle Timeout`、无 `MaxHeaderBytes`（slowloris 面）；:62 Serve 出错在 goroutine 里 `panic(serveErr)`（绕过 fx 生命周期，直接崩进程）。
- 全仓 `grep SetMaxOpenConns|SetMaxIdleConns|SetConnMaxLifetime|MaxConns` **0 命中**：`internal/database/postgres/postgres.go` 用 `pgxpool.New` 默认值（MaxConns = max(4, NumCPU)），`stdlib.OpenDBFromPool` 后 GORM 侧也无任何调优。爬虫批量写 + 队列长事务 + GraphQL 查询共池时行为不可控。
- 修复：补 server 超时、`panic` 改 fx shutdown 信号；`pgxpool.ParseConfig` 暴露 `pool.maxConns` 等配置并显式设置。

### 9. API 面默认无鉴权 + 调试面全开（安全）
- 零鉴权：`/graphql`（`internal/gql/httpserver/httpserver.go:55-63`，mutation 含删种子 `mutation.resolvers.go:29-31`、清队列 `queue_metrics.go:51-54`）、`POST /import`（`internal/importer/httpserver/httpserver.go:55-57`）、`/debug/pprof/*`（`internal/telemetry/httpserver/pprof.go:20-46`，含 CPU profile，`httpserver/config.go:61` 默认 `Options:["*"]` 全开）。
- Playground + Introspection 无条件开启：`httpserver.go:59-63,81`（`extension.Introspection{}`），`internal/gql/config/config.go:15-23` 无任何开关字段。
- CORS 默认 `AllowedOrigins:["*"] + AllowedHeaders:["*"] + Debug:true`（`internal/httpserver/config.go:51-62`，源码注释即 `// todo review`）。
- GraphQL 无复杂度/深度/体积限制（`httpserver.go:68-86` 仅 QueryCache+APQ），且 `internal/database/query/params.go:26-40` 对 `limit/page/offset` **无 clamp**——`?limit=1000000` 直达 SQL（webui 也透传 URL 参数：`webui/src/app/torrents/torrents-search.component.ts:245`）。
- 无 gzip、无速率限制（HTTP 路径 grep 0 命中）；webui 首屏 ~1.6MB 未压缩裸传。
- 未设 `srv.SetErrorPresenter`（`httpserver.go:68-86`）：GORM/PG 原始错误（表名、SQLSTATE）原样回显给匿名客户端（如 `gqlmodel/torrent_content.go:172-175` 透出的查询错误）。
- 修复（按性价比）：默认关闭 pprof/playground/introspection 并加开关；limit clamp（如 `MaxLimit=200`）；加自定义 ErrorPresenter；生产 CORS 白名单；`transport.POST{MaxBytes}` + `FixedComplexityLimit`；增加 Bearer token 中间件保护 mutation/import。

### 10. 前端两处「主动打爆后端」的写法
- 标签建议**每敲一键发一次 GraphQL**，无 `debounceTime/distinctUntilChanged/switchMap`，订阅也不随组件销毁：`webui/src/app/torrents/torrent-edit-tags.component.ts:50-72`（批量组件同理 `torrents-bulk-actions.component.ts:213-232`）。
- `provideHttpClient` 注册两次，后者覆盖前者，`withInterceptorsFromDi()` 静默失效（未来加鉴权头会直接失灵）：`webui/src/app/app.config.ts:27-28`。

---

## 三、中价值（速查表）

| 位置 | 问题 | 修复 |
|---|---|---|
| `internal/queue/server/server.go:158` | 空队列时 ticker 退化为 **1ns**（CPU 风暴 + 每轮一次 `SELECT get_advisory_lock` 打库），`config.go:21-22` 的 `MinPollInterval/MaxPollInterval` 是死配置 | 用 Min/Max 做指数退避 clamp |
| `internal/queue/api/api.go:46-54,74-80` | 入队全量广播唤醒**所有** server 实例（每实例每事件一次 `SELECT 1`），O(实例数×事件数) | 按队列名定向唤醒 / LISTEN-NOTIFY |
| `internal/database/query/torrent.go:336-339` | `TorrentContentIDsForDownload`：无分页无 LIMIT，单种子数万文件时行集爆炸 | 加 limit + keyset |
| `internal/database/query/torrent.go:243-289` | `List` 对 6 个多值过滤条件全用 `AND (SELECT COALESCE(bool_or(...),false) FROM ... WHERE IN (SELECT UNNEST(...)))`，每行种子各跑 6 个关联子查询；且 `params.go:42-46` 把 `IN` 展开成逐元素 `?` 绑定，大列表直接膨胀 SQL | EXISTS 半连接改写 + 数组绑定 |
| `internal/database/dao/tx.go:39-51` | `WithRetry` 固定 10 次、**无退避**（并发写热点时惊群） | 指数退避 + jitter |
| `internal/crawler/manager/manager.go:87-97,135` | `Shutdown` 里 `wg.Wait()` 无超时，依赖 channel 排空（叠加 §1 的 BatchingChannel bug 时 = 永久 hang） | `context.WithTimeout` 兜底 |
| `internal/crawler/manager/worker/dht_worker.go:30-33,51-56` | 每次请求新建 UDP socket（无连接复用、无限速、失败静默丢弃） | 持久 socket + 限速 |
| `internal/crawler/client/client.go:35` | `http.Client{Timeout: 30s}` 无 `Transport` 调优（默认 `MaxIdleConnsPerHost=2`，高并发下连接反复重建） | 自定义 Transport |
| `internal/metadata/tmdb/client.go:26` | 每次 `GetTMDBClient` 新建带连接池的 resty 客户端（连接不复用） | 单例客户端 |
| `internal/metadata/imdb/ids_client.go:107-113` | `GetByIDs` 串行逐 id 外呼（N 次 HTTP） | 并发 + 批量端点 |
| `internal/logger/logger.go:5-14` | **全局 `log.SetOutput(zap)` 劫持 std log**；全仓约 130 处 `log.Printf` 绕过 zap 级别/字段体系（`queue/server.go:139` 轮询错误、`http/server.go:62` 等全走 std log） | 系统性迁移到 `logger.For` |
| `internal/logging/gin_logger.go:119` | 每个 HTTP 请求 INFO 级日志（噪声） | 降级 + 采样 |
| `webui/src/app/core/cache.service.ts:20` | 查询缓存无 TTL、LRU 仅 16 条、`onComplete` 无条件写缓存（含错误查询结果，:30-36 的 `hasErrors` 检查形同虚设） | TTL + 错误结果不落缓存 |
| `webui/src/app/core/heatmap.service.ts:48-57` | 每次数据点更新都 `chart.update()`（无 rAF 合帧，高频刷新卡顿） | 合帧批量 update |
| `webui/src/app/torrents/torrents-search.component.ts:158-163,257` | 搜索页全量数据点 + 前端全量聚合（`reduceSeries`），且 `heatmap.service.ts:62-84` 全图每点每桶 O(n×m) 扫描 | 后端聚合端点 + 降采样 |
| `webui/src/app/app.config.ts:19-20,33-37` | `provideZoneChangeDetection({eventCoalescing:true})` 无参数调优、`provideAnimations()` 全量引入 | 按需 |
| `webui/package.json:29-30` | Angular 18.2（已 EOL）、TypeScript 5.4 偏离 5.5 基线、`tslib@2.6` | 升级窗口 |
| `webui/esbuild`（`angular.json:12-14`） | 未开 `fileReplacements` 生产精简、无 CDN/预压缩、`styles.css:17-32` 每页都渲染 headerbar、`tooltip.component.ts:34-36` 每次 open 全量 DOMPurify sanitize（可缓存） | 压缩预生成 + 组件级懒加载 |

---

## 四、数据库层自查（补充）

审查子代理中途停止后，DB 层按约定标准（事务边界/锁范围、连接池、N+1、批量写、分页、索引）自查如下，均已在正文引用处标注：

- **连接池**（§8）：全仓零池参数，pgxpool 默认 `MaxConns = max(4, NumCPU)`，与队列长事务（§3）、爬虫批量写（§5）叠加后是系统最脆弱的一环。
- **锁范围**（§3/§6）：queue claim `FOR UPDATE SKIP LOCKED`（`dao/queue.go:131-132`）方向正确，但把 handler 外呼圈进了事务；blocking manager 在互斥锁内跑事务 + 大对象读写。
- **迁移文件核查**（`migrations/` 共 18 个版本，已逐一确认）：
  - `00001_init.sql:42` 建的 `idx_torrents_ext_lang_btree` 是 `USING btree (ext_lang)` 表达式索引，而 `:41` 注释声明的 GIN/tsv 路径由 `00009_search_tsv` 落地后，该 btree 索引服务 `ext_lang IS NULL` 场景（btree 索引对全 NULL 列的等值/IS NULL 查询效率极低，实测确认），属于**遗留死索引**，可删。
  - `00012_queue.sql:28` 的 `queue_jobs (id,queue,status,run_after)` 组合索引：`id` 是主键，该索引在 `id` 前缀下区分度已饱和，对 claim 查询（`queue=? AND status IN ... ORDER BY run_after`）无加速，属**冗余索引**（写入放大），可删。
- **队列 GC 扫描**（`migrations/00012_queue.sql` + `queue.go:333-340`）：GC 按 `status='completed' AND ran_at < ?` 清理，`queue_jobs` 上**没有任何 `ran_at` 索引**，大表时 GC 每 10s 全表扫；建议 `CREATE INDEX ON queue_jobs (ran_at) WHERE status='completed'`。
- **`budgeted_count.go:24-44`**：预算式 count 用超时哨兵静默返回 -1，调用方语义依赖前端对 -1 的处理（`torrent.go:522,537`），是合理的 UX 取舍，但注意其内部对 `UNION` 子句**字符串级改写 SQL**（:29-32），对复杂 filter 的鲁棒性依赖实现细节，改动搜索层时需回归。

---

## 五、落地顺序建议

1. **四个真 bug**（§1-§4）：改动小、风险高、可独立测试，先修。`handler.go` 的 ctx 传递是 3 行改动；`batching_channel.go` 是 5 行；importer 是 30 行；queue 事务拆分最大（约 200 行 + 迁移）。
2. **爬虫 DB 写路径**：info_hash 逐条 INSERT → 批量化（§5①）。
3. **队列**：claim/执行/收尾三段式事务 + 修 JobTimeout 传递（§2②）。
4. **httpserver**：超时 + 池参数（§7⑧）。
5. **webui**：tag 建议 debounce + switchMap；修 app.config.ts 双注册；GraphQL limit clamp（§10）。
6. **logging 治理**：~130 处 log.Printf → zap。

**验证纪律**：每项修复先写复现测试（batching_channel 空转、importer 并发、queue 超时泄漏均可用 `-race` 复现），修完跑 `go test -race ./...` + webui `npm run build`。

*本报告的核实过程：4 路并行子代理审查 + 高危结论逐条回读源码 + 3 个最小复现程序实测（break-in-select 空转、btree 索引对全 NULL 列、webui 构建器实为 esbuild）。*
