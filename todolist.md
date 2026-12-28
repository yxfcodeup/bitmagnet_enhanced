# bitmagnet_enhanced 源码修复实施计划（todolist）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers-writing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
>
> 本文件同时是修复方案、实施计划和可勾选 todolist。开始编码前先阅读“执行前门禁”和“方案总览”；标有“决策门”的任务必须得到维护者确认后才能执行。

**Goal:** 修复当前已证实的并发正确性缺陷，并为公开 HTTP/GraphQL、数据库连接和队列迁移补上可验证的安全与容量边界，不进行全仓重构。

**Architecture:** 按风险拆成 5 个可独立合并的修复包：P0 正确性、HTTP/GraphQL 边界、安全默认值、数据库可运维性、前端与导入性能。每个任务都先写会失败的回归测试，再做最小实现，最后运行对应测试；P0 修复不依赖后续安全默认值调整。

**Tech Stack:** Go 模块声明 Go 1.23.6（本机工具链 Go 1.24.3）、PostgreSQL + pgx/v5 + GORM/gen、gqlgen v0.17.64、goose v3、Angular 18 + RxJS + Apollo。

**Spec:** 没有单独的设计稿；本计划以 2026-12-28 对当前源码的只读审计为依据。历史 `docs/optimization-report.md` 与当前分支存在路径和事实偏差，只作背景资料，不作验收依据。

## 执行前门禁

- [ ] **确认基线：** 工作区已有未提交改动（blocking、队列租约、Duration、00021/00022 迁移）。实施者必须先阅读这些改动，经用户同意后将其保存为独立的 WIP 提交或补丁；不得 `reset`、覆盖或混入下面的修复提交。
- [ ] **确认计划与决策门：** 批准本计划的范围与优先顺序，并单独确认 Task 5 的安全默认值变更；该任务会改变现有部署的监听地址和默认开放组件，属于有意的破坏性安全修复。
- [ ] **准备验证环境：** Go 测试使用仓库内缓存，避免 Windows 沙箱写入默认缓存失败：

```powershell
$root = (Get-Location).Path
$env:GOCACHE = Join-Path $root '.gocache\build'
$env:GOTMPDIR = Join-Path $root '.gocache\tmp'
New-Item -ItemType Directory -Force -Path $env:GOCACHE, $env:GOTMPDIR | Out-Null
```

- [ ] **准备一次性数据库：** 仅在可丢弃的 PostgreSQL 数据库上设置 `BITMAGNET_TEST_DATABASE_URL`，先执行全部 goose 迁移；绝不能指向真实部署。没有该环境时，相关集成测试必须报告为 skipped，不能声称已验证迁移锁或真实执行计划。
- [ ] **建立分支：** 每个修复包使用一个独立分支/PR；同一时间只让一个实施者修改一个包，避免彼此覆盖。

## 方案总览

| 工作包 | 任务 | 解决的问题 | 主要改动面 | 建议发布单位 |
|---|---|---|---|---|
| P0 正确性 | Task 1 | 自动 flush 期间新增的阻塞 hash 留在内存，未自动落盘 | `internal/blocking` | PR-1 |
| P0 正确性 | Task 2 | 已过期 deadline 的任务永不耗尽重试 | `internal/queue/server` | PR-1 |
| P1 可用性 | Task 3 | HTTP 无超时、Serve 错误 panic 崩进程 | `internal/httpserver` | PR-2 |
| P1 可用性 | Task 4 | GraphQL 请求体/复杂度/分页无资源上限 | `internal/gql/httpserver`、`internal/database/query` | PR-2 |
| P1 安全 | Task 5（决策门） | 默认全网监听、CORS 全开、调试与导入端点默认开启 | `internal/httpserver`、部署文档/示例 | PR-3 |
| P2 可运维性 | Task 6 | 数据库连接池不可配置 | `internal/database/postgres` | PR-4 |
| P2 可运维性 | Task 7 | 队列迁移全表回填/普通建索引阻塞写入，旧 worker 数据无清理期限 | `migrations`、`internal/queue/server` | PR-4 |
| P3 体验/吞吐 | Task 8 | 编辑组件逐键请求建议、批量组件输入时不刷新、订阅泄漏、重复 HttpClient provider | `webui/src/app/torrents`、`app.config.ts` | PR-5 |
| P3 体验/吞吐 | Task 9 | JSONL 导入逐 rune 扫描、逐条 goroutine、等待计时被持续重置 | `internal/importer` | PR-5 |

### 关键设计取舍

1. **Task 1 不能简单改成“所有自动 flush 都阻塞等锁”。** 现有设计目标之一是普通 `Block`/`Filter` 不被存储 IO 卡住；修复必须同时保证不丢唤醒和低延迟。推荐由一个持有 `flushMutex` 的所有者持续 drain，配合明确的 `flushRequested` 信号和释放锁后的再检查，消除 `TryLock` 失败后的丢失唤醒窗口。
2. **Task 2 保留“首次执行不计重试，后续每次领取都计一次尝试”的既有语义。** 仅把递增动作移到 deadline 分支之前，不改变 `MaxRetries` 对正常失败任务的含义。
3. **Task 3 的全局超时默认值必须可配置。** WebSocket、长时间 `/import` 上传和 pprof profile 对写超时敏感；本计划取 5 分钟保守默认值，并记录超长导入需要调大或走反向代理。若实测会破坏合法工作流，应调整默认值而不是删除超时字段。
4. **Task 4 先做资源上限，不引入自研深度遍历。** gqlgen v0.17.64 内置 `extension.FixedComplexityLimit`，没有内置 DepthLimit；本轮用“请求体上限 + 查询复杂度 + 分页上限”封住主要风险，深度限制留待升级 gqlgen 或另立设计。
5. **Task 5 不实现账号/RBAC 系统。** 它只提供安全的网络与调试默认值；需要远程多用户访问时，由维护者选择反向代理认证或另立鉴权设计。仅做本任务不等于完整的公网多租户方案。
6. **Task 7 在迁移中不再全量回填。** 新增 `archive_after` 保持可空，新代码写入终态时设置它；GC 保留旧表达式清理 `archive_after IS NULL` 的历史行及滚动升级期间旧 worker 完成的行。索引改为并发创建，迁移本身声明非事务。

## 文件与职责地图

- `internal/blocking/manager.go`：阻塞列表内存状态、自动/显式 flush 协调；`manager_test.go` 负责并发与持久化回归。
- `internal/queue/server/server.go`：任务领取、尝试执行、收尾；新增 `attempt.go`/`attempt_test.go` 隔离纯重试/deadline 逻辑，`lease.go`/`lease_test.go` 负责收尾状态。
- `internal/httpserver/config.go`：HTTP 超时、监听地址、默认组件、CORS 默认值；`server.go` 创建 `http.Server` 与传播 Serve 错误；同目录新增测试。
- `internal/gql/httpserver/config.go`：GraphQL 资源上限与可选调试界面；`httpserver.go` 装配限制；`internal/gql/gqlfx/module.go` 注册 `gql_http` 配置模块。
- `internal/database/query/params.go`：分页参数归一化与错误；`internal/database/query/params_test.go` 验证边界。
- `internal/database/postgres/config.go`、`postgres.go`：连接池配置与解析；同目录新增测试。
- `migrations/00022_queue_lease_and_indexes.sql`：未发布的迁移直接改写；若已应用到任何共享环境，则冻结 00022，另建后继迁移。`queue_integration_test.go` 覆盖 GC 兼容与索引。
- `internal/importer/importer.go`、`internal/importer/httpserver/httpserver.go`：缓冲提交与 JSONL 解析；对应测试与基准。
- `webui/src/app/torrents/torrent-edit-tags.component.ts`、`torrents-bulk-actions.component.ts`、`app.config.ts`：前端建议请求与 HttpClient provider。

## Review Focus

以下输入/故障模式最容易被局部测试漏掉，每个都必须在所属任务中固定成测试：

1. flush IO 进行中并发 `Block`，以及释放锁边界上的丢失唤醒；修复后不调用额外 `Flush` 也必须最终持久化。
2. 状态为 `retry`、已到 deadline 的任务再次被领取；尝试数必须增长并最终失败，handler 不能被调用。
3. 超大请求体、超大 `limit`、导致乘法溢出的 `page`、超大 `offset`，以及 GraphQL 复杂度超限；必须被拒绝/截断在进入重查询前。
4. 全局 `ReadTimeout`/`WriteTimeout` 对 WebSocket、`/import`、pprof 的影响；测试至少验证合法长连接不会被新的全局值无意截断，超长导入有配置出口。
5. 滚动升级时旧 worker 写入 `archive_after IS NULL` 的终态任务，以及在线迁移期间的并发 INSERT/UPDATE；GC 必须最终清理，迁移不能持有长写锁。

---

## Task 1：修复 blocking 自动 flush 的持久化缺口

**优先级别：** P0，先于其他性能优化。

**Files:**
- Modify: `internal/blocking/manager.go`
- Test: `internal/blocking/manager_test.go`
- Reference: `internal/blocking/store.go` 的 `bloomStore.Sync` 契约；不得改变其对外接口，除非同时补齐伪存储与集成测试。

**Interfaces:**
- Consumes: 现有 `Manager` 接口 `Filter(ctx, []protocol.ID) ([]protocol.ID, error)`、`Block(ctx, []protocol.ID, bool) error`、`Flush(ctx) error`，以及测试用 `testBloomStore`。
- Produces: 不新增公开 API；内部新增“自动 flush 请求不能丢失”的不变量。`Block(..., false)` 在被其他 flush 占用时仍应快速返回，但该次请求必须由当前或下一轮 flush 负责；`Block(..., true)` 与 `Flush(ctx)` 返回时，对应请求必须已持久化成功或返回错误。

### 实施步骤

- [ ] **Step 1：写最小失败回归测试。** 在 `manager_test.go` 增加 `TestBlockingAutoFlushDrainsHashesAddedDuringFlush`：初始化 fake store；`maxBufferSize = 1`；先 `Filter(ctx, nil)`；用 `beforeSync` 卡住第一个 hash 的自动 flush；并发 `Block(second, false)` 并断言它快速返回；释放 store；**不再调用 `Flush`**，用带超时的轮询断言 `second` 已出现在持久化批次中且最终 `buffer` 为空。同时让第二个 manager 调用 `Filter(ctx, []ID{second})`，断言返回空（即已被阻塞）。
- [ ] **Step 2：加并发压力回归。** 增加 `TestBlockingConcurrentAutoFlushIsEventuallyDurable`：多个 goroutine 并发调用 `Block(hash, false)`（至少 8 个生产者、每个 100 个唯一 hash），`maxBufferSize=16`；所有调用返回后不额外 `Flush`，轮询断言所有 hash 都持久化、最终 buffer 为空。测试必须使用 `-race` 运行。
- [ ] **Step 3：确认红灯。** 运行：

```powershell
go test ./internal/blocking -run 'TestBlockingAutoFlushDrainsHashesAddedDuringFlush|TestBlockingConcurrentAutoFlushIsEventuallyDurable' -count=1
```

预期：新测试因第二个/尾部 hash 未被自动重新调度而超时失败；现有测试仍通过。

- [ ] **Step 4：实现无丢失唤醒的自动 flush。** 在 `manager.go` 中把“是否需要后续 flush”做成显式协调状态，由一个持有 `flushMutex` 的 flush 所有者在循环中排空需要自动落盘的 buffer；当 `TryLock` 失败或生产者在临界边界追加数据时，信号必须保留到下一个所有者观察到。保留约束：`m.mutex` 只保护内存状态、绝不跨 `store.Sync` 持有；只删除本次快照中的 pending；失败时不删除 buffer；`Filter`/`Block` 在已有 flush 进行时不等待 DB IO。不得用 busy-spin。
- [ ] **Step 5：运行定向和竞态测试。**

```powershell
go test -race ./internal/blocking -count=1
```

预期：包括 `TestBlockingFilterDoesNotWaitForStoreIO`、两个新回归及已有 checkpoint/失败重试测试全部 PASS；如果设置了一次性数据库，再运行 `BITMAGNET_TEST_DATABASE_URL` 的 store 集成测试并确认不留下测试数据。

- [ ] **Step 6：提交。**

```powershell
git add internal/blocking/manager.go internal/blocking/manager_test.go
git commit -m "fix(blocking): drain auto flush backlog without losing wakeups"
```

---

## Task 2：修复已过期 deadline 任务无限重试

**优先级别：** P0，可与 Task 1 同一 PR 合并，但保持独立提交。

**Files:**
- Create: `internal/queue/server/attempt.go`
- Create: `internal/queue/server/attempt_test.go`
- Modify: `internal/queue/server/server.go`（将 `handleJob` 中尝试准备/执行部分改为调用新 helper）
- Modify: `internal/queue/server/lease_test.go`（补最大重试后失败的收尾断言）

**Interfaces:**
- Consumes: `handler.Exec(ctx context.Context, handler handler.Handler, job model.QueueJob) error`，以及现有 `ErrJobExceededDeadline`、`finalizeJobOnQuery`。
- Produces: `func runJobAttempt(ctx context.Context, h handler.Handler, job *model.QueueJob, now time.Time) error`。前置条件：`job` 已被领取；对任何非 `pending` 的领取先 `job.Retries++`，再判断 deadline，过期返回 `ErrJobExceededDeadline` 且不调用 handler；未过期才调用 `handler.Exec`。

### 实施步骤

- [ ] **Step 1：写重试计数失败测试。** 在 `attempt_test.go` 增加 `TestRunJobAttemptCountsExpiredRetry`：`job.Status=retry`、`Retries=1`、`MaxRetries=2`、`Deadline=now-1s`；handler 若被调用就失败；断言返回错误 `errors.Is(err, ErrJobExceededDeadline)`、`job.Retries==2`、handler 调用次数为 0。
- [ ] **Step 2：写正常语义保护测试。** 增加 `TestRunJobAttemptOnlyCountsRetries`：覆盖 `pending` 首次执行不递增、`retry` 未过期执行前递增、deadline 未过期的 retry 会执行 handler。
- [ ] **Step 3：确认红灯。** 运行 `go test ./internal/queue/server -run 'TestRunJobAttempt' -count=1`；在 helper 尚未实现/仍沿用旧分支时，第一个测试必须失败（旧逻辑中过期 retry 的 `Retries` 不变）。
- [ ] **Step 4：实现 `runJobAttempt` 并接入 `handleJob`。** 将 `server.go` 当前先判断 deadline、后递增 retries 的分支整体移入 helper；先递增（仅非 pending），再判断 deadline，再执行。保持日志、返回的 jobID、`processed` 以及收尾 CAS 语义不变。
- [ ] **Step 5：补最终状态测试。** 在 `lease_test.go` 增加 `TestFinalizeJobFailsAtMaxRetries`：`job.Retries == job.MaxRetries` 且 `jobErr != nil` 时，sqlmock 断言写入的 status 为 `failed`、retries 保持该值；并断言未超过上限时仍写 `retry`。
- [ ] **Step 6：运行测试。**

```powershell
go test ./internal/queue/server -count=1
go test ./internal/queue/... -count=1
```

预期：全部 PASS。若提供一次性数据库，额外执行 queue 集成用例，确认租约 CAS、GC 和索引测试通过。

- [ ] **Step 7：提交。**

```powershell
git add internal/queue/server/attempt.go internal/queue/server/attempt_test.go internal/queue/server/server.go internal/queue/server/lease_test.go
git commit -m "fix(queue): exhaust retries for expired deadlines"
```

---

## Task 3：补齐 HTTP 服务超时并取消 Serve 错误 panic

**优先级别：** P1，先于 Task 5 的默认值调整。

**Files:**
- Modify: `internal/httpserver/config.go`
- Modify: `internal/httpserver/server.go`
- Create: `internal/httpserver/config_test.go`
- Create: `internal/httpserver/server_test.go`

**Interfaces:**
- Consumes: 现有 `httpserver.Config`、`httpserver.New(p Params) Result`、`worker.NewWorker`。
- Produces: `Config` 新字段 `ReadHeaderTimeout time.Duration`、`ReadTimeout time.Duration`、`WriteTimeout time.Duration`、`IdleTimeout time.Duration`、`MaxHeaderBytes int`；`NewDefaultConfig()` 默认值依次为 `5s`、`5m`、`5m`、`2m`、`1<<20`。新增仅供包内调用的构造函数：

```go
func newHTTPServer(cfg Config, handler http.Handler) *http.Server
func serveHTTP(srv *http.Server, ln net.Listener, onError func(error))
```

- `serveHTTP` 仅在 `srv.Serve` 返回非 nil 且不是 `http.ErrServerClosed` 的错误时调用 `onError(err)`，不得 panic；`httpserver.New` 里的回调记录错误，并通过注入的 `fx.Shutdowner` 请求非零退出。

### 实施步骤

- [ ] **Step 1：写配置失败/期望测试。** 在 `config_test.go` 断言 `NewDefaultConfig()` 的五个新字段为上述值；`server_test.go` 断言 `newHTTPServer(cfg, handler)` 把五个值原样赋给 `http.Server`（含 `MaxHeaderBytes`）。
- [ ] **Step 2：写错误传播测试。** 用测试用 `net.Listener` 让 `Serve` 立即返回一个非 `ErrServerClosed` 错误，断言 `onError` 收到该错误且 goroutine 不 panic；再用正常 `http.Server.Close` 使 Serve 返回 `ErrServerClosed`，断言 `onError` 不被调用。不要用真实固定端口或无限 sleep。
- [ ] **Step 3：确认红灯。** 运行 `go test ./internal/httpserver -run 'Test(NewDefaultConfig|NewHTTPServer|ServeHTTP)' -count=1`；预期当前代码因没有这些字段/构造函数而失败。
- [ ] **Step 4：实现 Config 字段、默认值与 `newHTTPServer`。** 在 `New` 的启动路径用该构造函数；保留原 `net.Listen` 和 `Shutdown` 流程；注入 `fx.Shutdowner` 到 `Params`，启动 goroutine 中改为 `serveHTTP(s, ln, func(err){ p.Logger.Errorw(...); _ = p.Shutdowner.Shutdown(fx.ExitCode(1)) })`。
- [ ] **Step 5：验证超时配置真实生效且流式端点可配置。** 运行 `go test ./internal/httpserver/... -count=1`。在配置文档中说明：默认 5 分钟读写超时；超过 5 分钟的 `/import`、pprof trace/profile 需调大 `http_server.read_timeout`/`write_timeout` 或由反向代理承载。验证使用 httptest 慢头/慢请求时能在超时后关闭，不写脆弱的长耗时测试进默认套件。
- [ ] **Step 6：提交。**

```powershell
git add internal/httpserver
git commit -m "fix(http): bound server timeouts and handle serve errors"
```

---

## Task 4：为分页和 GraphQL 请求设置资源上限

**优先级别：** P1，是 Task 5 的前置；本任务不关闭现有 GraphQL 功能，只添加限制并让调试开关配置化。

**Files:**
- Create: `internal/gql/httpserver/config.go`
- Modify: `internal/gql/httpserver/httpserver.go`
- Modify: `internal/gql/gqlfx/module.go`
- Modify: `internal/database/query/params.go`
- Create: `internal/database/query/params_test.go`
- Create: `internal/gql/httpserver/httpserver_test.go`

**Interfaces:**
- Consumes: `configfx.NewConfigModule[T](key, defaultValue)`、gqlgen `extension.FixedComplexityLimit(limit int)`、`extension.Introspection{}`、`playground.Handler`、`httpserver.Params`。
- Produces: `gqlhttp.Config`（包名沿用 `httpserver`，类型名 `Config`，配置键 `gql_http`）字段：

```go
type Config struct {
    MaxBodyBytes       int64
    MaxQueryComplexity int
    AllowPlayground    bool
    AllowIntrospection bool
}
```

  默认值：`MaxBodyBytes=1<<20`（1 MiB）、`MaxQueryComplexity=5000`、`AllowPlayground=false`、`AllowIntrospection=false`。`NewDefaultConfig() Config` 返回这些值。
- Query 层新增常量 `MaxSearchLimit uint = 200`、`MaxSearchOffset uint = 1_000_000`；新增包内函数 `func (s SearchParams) pagination() (uint, uint, error)`。规则：`Limit` 无效时保持无上限（内部处理器依赖这一点）；`Limit` 有效且大于 200 时归一为 200；`page/offset` 用防溢出算术计算最终 offset；最终 offset 超过 1,000,000 或计算溢出时返回错误；显式 `Limit=0` 保持 count-only 语义。`Option()` 的签名不变，校验失败通过返回一个会使 `Option` 应用报错的选项传出，不能 panic。

### 实施步骤

- [ ] **Step 1：写分页边界失败测试。** 在 `params_test.go` 用现有 `dao.Query`/内存生成器能构造的 OptionBuilder 或专用伪 builder 断言：`Limit=1_000_000` 得到 200；`Limit=200` 不变；`Limit=0` 不变；`Limit` 未设置时不受影响；`Page=math.MaxUint` 与有效 limit 组合返回 overflow 错误；`Offset=1_000_001` 返回错误；`Page=2, Limit=20, Offset=5` 得到 offset 25。
- [ ] **Step 2：写 GraphQL HTTP 保护测试。** 在 `httpserver_test.go` 用 `httptest`：超过 1 MiB 的 POST 返回 413 且不会调用执行器；复杂度超过配置值的查询返回 `COMPLEXITY_LIMIT_EXCEEDED`（将测试配置阈值设小以稳定触发）；默认配置下 Introspection 请求被拒绝、GET Playground 不返回 200；将两个 Allow 开关设为 true 时同一请求可用。测试不得连接真实数据库，使用最小可执行 schema 或捕获型 stub。
- [ ] **Step 3：确认红灯。** 运行：

```powershell
go test ./internal/database/query -run 'TestSearchPagination' -count=1
go test ./internal/gql/httpserver -count=1
```

预期：新测试因当前无 clamp、无 Config/保护中间件而失败。

- [ ] **Step 4：实现分页归一化并接入 `SearchParams.Option()`。** 将 limit/page/offset 计算集中到 `pagination()`，保留 `SearchString`、排序、`TotalCount`、`HasNextPage`、`Cache`、`AggregationBudget` 行为不变；所有 GraphQL 搜索输入（torrent content、files、queue jobs）通过现有 `SearchParams` 自动获得保护。
- [ ] **Step 5：实现 `gql_http` 配置与服务装配。** 在 `gqlfx.New()` 注册 `configfx.NewConfigModule[Config]("gql_http", httpserver.NewDefaultConfig())`（为包 import 起别名避免与 `internal/gql/config` 冲突）；`httpserver.New` 注入 `Config` 并传给 `newServer(es, cfg)`。对携带 HTTP 请求体的 POST 与 MultipartForm 路径在进入 gqlgen 前用 `http.MaxBytesReader` 限制 body（超限返回 413）；GET 查询体量由 URL/请求头上限约束，WebSocket 帧不适用 HTTP body 包装，保留其当前消息限制并在测试中确认不会被本次中间件误伤；注册 `extension.FixedComplexityLimit(cfg.MaxQueryComplexity)`，它适用于所有 transport 创建的 operation；按开关注册 Introspection 与 Playground GET。保留 APQ/query cache。**不要**在本任务引入不存在的 DepthLimit API 或手写 AST 深度引擎。
- [ ] **Step 6：运行测试。**

```powershell
go test ./internal/database/query ./internal/gql/httpserver ./internal/gql/gqlfx -count=1
go test ./internal/gql/... -count=1
```

预期：全部 PASS；`go vet` 无新增问题。记录：复杂度限制不等于行数限制，行数由 Step 4/5 的分页上限与后续认证共同约束。

- [ ] **Step 7：提交。**

```powershell
git add internal/database/query/params.go internal/database/query/params_test.go internal/gql/httpserver internal/gql/gqlfx/module.go
git commit -m "feat(graphql): add request limits and pagination guards"
```

---

## Task 5：安全默认值（决策门，破坏性变更）

**优先级别：** P1；必须得到维护者批准。若未批准，只保留 Task 4 的显式可配置保护，不执行本任务。

**Files:**
- Modify: `internal/httpserver/config.go`
- Modify: `internal/httpserver/config_test.go`
- Modify: `bitmagnet.io/setup/configuration.md`
- Modify: `docker-compose.yml`
- Modify: 安装文档中展示 `ports: 3333` 的部署示例（先检索 `bitmagnet.io/setup/installation.md` 和其他示例，只改自带 Web/API 端口的服务定义）。

**Interfaces:**
- Consumes: `httpserver.resolveOptions(param []string, options []Option)`、Task 4 的 `gql_http` 开关。
- Produces: 新默认值：`LocalAddress="127.0.0.1:3333"`；`Options=[]string{"cors","graphql","health","prometheus","torznab","webui"}`（`pprof`、`import` 改为显式 opt-in）；`Cors.AllowedOrigins=[]string{}`、`Cors.AllowedHeaders=[]string{}`、`Cors.Debug=false`。现有 `Options` 中出现 `"*"` 仍保持“显式启用全部”的兼容语义；用户显式填写的地址/CORS 覆盖默认值。

### 实施步骤

- [ ] **Step 1：把行为固化成默认配置测试。** 在 `config_test.go` 断言 `NewDefaultConfig()` 返回上述 loopback、组件列表、CORS 默认值；使用 `resolveOptions` 构造与主机关联的组件键集合，断言默认解析结果不包含 `pprof` 和 `import`，但包含 `graphql`、`webui`、`health`、`prometheus`、`torznab`、`cors`；显式 `["*"]` 或 `["pprof"]` 时目标组件被启用。
- [ ] **Step 2：确认红灯。** 运行 `go test ./internal/httpserver -run 'TestDefaultSecurity|TestResolveOptions' -count=1`；旧默认会因监听 `:3333`、全开、CORS `*`/Debug 而失败。
- [ ] **Step 3：修改默认值。** 仅调整 `NewDefaultConfig()`；保留 `resolveOptions` 对未知键报错的行为。复核同源 Web UI：它由同一端口提供静态资源与 `/graphql`，不需要跨域 CORS；本地开发或其他源 UI 如需访问，按文档显式配置 `http_server.cors.allowed_origins`。
- [ ] **Step 4：同步部署示例与升级说明。** 在容器化示例中显式为需要从容器外访问的实例设置监听地址（配置路径 `http_server.local_address`，环境变量 `HTTP_SERVER_LOCAL_ADDRESS=":3333"`）；默认不再暴露 pprof/import，需要时通过 `HTTP_SERVER_OPTIONS` 显式加入。`configuration.md` 更新默认值和迁移说明；发布说明写明升级者如何恢复旧行为、为何不推荐直接恢复全部。不要修改用户私有配置。
- [ ] **Step 5：验证。**

```powershell
go test ./internal/httpserver/... -count=1
go test ./internal/gql/httpserver -count=1
```

预期：全部 PASS。手工在临时目录用默认配置启动，确认只监听 `127.0.0.1:3333`、`GET /debug/pprof/` 和 `POST /import` 不存在、同源 `/webui/` 与 `/graphql` 正常；再用显式配置验证两种组件可恢复。此步骤只做验证，不把临时配置提交到仓库。

- [ ] **Step 6：提交（破坏性默认值单独提交）。**

```powershell
git add internal/httpserver/config.go internal/httpserver/config_test.go bitmagnet.io/setup/configuration.md docker-compose.yml
git commit -m "fix(security): secure HTTP defaults and require opt-in for debug surfaces"
```

---

## Task 6：显式配置 PostgreSQL 连接池

**优先级别：** P2；与 Task 7 同一 PR 时可独立提交、独立回滚。

**Files:**
- Modify: `internal/database/postgres/config.go`
- Modify: `internal/database/postgres/postgres.go`
- Create: `internal/database/postgres/config_test.go`
- Modify: `bitmagnet.io/setup/configuration.md`

**Interfaces:**
- Consumes: `pgxpool.ParseConfig(dsn string) (*pgxpool.Config, error)`、`pgxpool.NewWithConfig(ctx, cfg)`。
- Produces: `postgres.Config` 新字段 `MaxConns int32`、`MinConns int32`、`MaxConnLifetime time.Duration`、`MaxConnIdleTime time.Duration`、`HealthCheckPeriod time.Duration`。默认值：`16`、`2`、`30m`、`5m`、`1m`。新增包内函数 `func (c Config) poolConfig() (*pgxpool.Config, error)`：解析 DSN 后写入上述字段，并验证 `MaxConns > 0`、`MinConns >= 0`、`MinConns <= MaxConns`、时间字段非负；非法配置返回明确错误。

### 实施步骤

- [ ] **Step 1：写失败测试。** `config_test.go` 断言默认值；断言 `poolConfig()` 返回的 `MaxConns` 等字段等于配置值；断言 `MinConns=20, MaxConns=10`、负超时、`MaxConns=0` 被拒绝。不要通过真实拨号验证，只检查解析后的配置。
- [ ] **Step 2：确认红灯。** 运行 `go test ./internal/database/postgres -run 'TestPoolConfig' -count=1`；旧代码因字段/函数不存在失败。
- [ ] **Step 3：实现 Config 字段与 `poolConfig()`。** `poolConfig()` 用 `pgxpool.ParseConfig(c.CreateDSN())`（保留 DSN 优先语义），再赋值；`New` 中替换 `pgxpool.New(ctx, p.Config.CreateDSN())` 为解析并 `NewWithConfig`。保留原有 ping 重试、lazy pool、WaitGroup 与关闭顺序；不改变 `stdlib.OpenDBFromPool`。
- [ ] **Step 4：补配置文档与容量说明。** 写清 `postgres.max_conns` 等路径及环境变量，给出约束：实例数 × `max_conns` 必须小于 PostgreSQL 可用连接预算；默认值只是起点，按实测连接池等待和数据库 CPU 调整，不要盲目调大。
- [ ] **Step 5：验证。**

```powershell
go test ./internal/database/postgres -count=1
go test ./internal/database/... -count=1
```

预期：全部 PASS。条件允许时对一次性数据库启动应用，确认 `pg_stat_activity` 中连接数不超过 16 且慢查询/关闭时连接释放。

- [ ] **Step 6：提交。**

```powershell
git add internal/database/postgres bitmagnet.io/setup/configuration.md
git commit -m "feat(postgres): expose and validate connection pool settings"
```

---

## Task 7：把队列租约/GC 迁移改为在线兼容方案

**优先级别：** P2；必须与 Task 2 的队列代码一起评估发布顺序。若 00022 已应用到任何共享/生产数据库，禁止直接修改已执行迁移，改为新增后继迁移。

**Files:**
- Modify: `migrations/00022_queue_lease_and_indexes.sql`
- Modify: `internal/queue/server/server.go` 的 `deleteExpiredQueueJobs`
- Test: `internal/queue/server/queue_integration_test.go`
- Reference: `internal/database/migrations/migrator.go`（goose 入口）；`migrations/00021_bloom_filter_deltas.sql` 不动。

**Interfaces:**
- Consumes: `queue_jobs.archive_after`、`queue_jobs.lease_id`、`model.QueueJobStatusProcessed/Failed`、goose `-- +goose NO TRANSACTION`。
- Produces: 迁移不再 `UPDATE queue_jobs` 全表回填；列 `archive_after` 保持 nullable。创建 `queue_jobs_claim_idx`、`queue_jobs_archival_idx` 使用 `CREATE INDEX CONCURRENTLY`（配 `IF NOT EXISTS`，失败重试前清理 invalid index），删除旧索引用 `DROP INDEX CONCURRENTLY IF EXISTS`。`deleteExpiredQueueJobs(ctx) (int64,error)` 语义不变，内部拆成两次 DELETE 并返回数量之和：
  1. 新行：`status IN ('processed','failed') AND archive_after < now`，继续命中 `queue_jobs_archival_idx`；
  2. 兼容行：`status IN ('processed','failed') AND archive_after IS NULL AND ran_at IS NOT NULL AND ran_at + archival_duration < now`，清理历史行与旧 worker 写入的行。

### 实施步骤

- [ ] **Step 1：先更新集成测试以覆盖兼容行。** 在 `TestQueueGarbageCollectionUsesFinalizedArchiveDeadline` 增加：终态 `archive_after IS NULL` 且已过期 → 删除；同条件未过期 → 保留；`ran_at IS NULL` 的损坏/非终态行不删；新行走索引路径仍删除。断言返回 total 为删除行数之和。再在 `TestQueueClaimAndGCQueriesHaveMatchingIndexes` 验证第一段新行 GC 查询仍使用 `queue_jobs_archival_idx`。将新增测试标记为依赖 `BITMAGNET_TEST_DATABASE_URL`，无数据库时允许 skip 但执行者必须记录。
- [ ] **Step 2：建立一次性数据库基线并确认新测试失败。** 新建空库，对当前迁移执行 `go run ./internal/dev migrate up`，设置 `BITMAGNET_TEST_DATABASE_URL` 后运行：

```powershell
go test ./internal/queue/server -run 'TestQueue(GarbageCollection|ClaimAndGCQueries)' -count=1 -v
```

预期：新增的兼容行测试失败（当前 NULL `archive_after` 永不被 GC）；记下迁移耗时作为后续对照。

- [ ] **Step 3：改写迁移为在线、无回填版本。** 在 `00022_queue_lease_and_indexes.sql` 的 Up 使用 `-- +goose NO TRANSACTION`：只添加两列、并发构建/替换索引、不执行全表 UPDATE。Down 同样以并发方式删索引后再删列，并明确数据回滚限制（删列不可恢复租约令牌/归档时间）。如果 goose 版本对 `NO TRANSACTION` 语法要求放在 Up 标记之后，按 goose v3.24.1 文档调整并用一次性库实际往返验证 Up/Down。
- [ ] **Step 4：实现 GC 双路径。** 在 `server.go` 的 `deleteExpiredQueueJobs` 中用同一 `now` 参数执行两条删除并累加 `RowsAffected`；保持注释说明第一段走部分索引，第二段只服务历史/滚动升级兼容行。不要使用 `OR` 把新行索引计划退化，也不要重新加全表回填。
- [ ] **Step 5：验证在线性与执行计划。** 在一次性数据库：重新建空库并 `migrate up`；插入至少 100k 行 queue_jobs（含终态、重试、NULL archive_after）后，在一个会话持续 INSERT/UPDATE，另一个会话执行迁移（可用 `migrate down-to 21` 再 up 的测试库），断言写入不被长时间阻塞、最终测试数据状态符合预期。实际锁定监控用 `pg_stat_activity.wait_event_type`/`pg_locks` 记录；不把具体环境相关秒数写死为单元断言。运行：

```powershell
go test ./internal/queue/server -run 'TestQueue' -count=1 -v
```

预期：有一次性库时全部 PASS；无数据库时明确标注 skipped，不能作为上线验证完成。

- [ ] **Step 6：提交。**

```powershell
git add migrations/00022_queue_lease_and_indexes.sql internal/queue/server/server.go internal/queue/server/queue_integration_test.go
git commit -m "perf(queue): make lease migration online and keep legacy GC compatible"
```

**发布顺序：** 先执行迁移（旧二进制遇到新 nullable 列可继续工作），再滚动部署新二进制；旧二进制写出的 NULL `archive_after` 终态行由第二段 GC 清理。回滚应用时保留列/索引，不要立刻执行 Down；Down 仅用于确认没有新数据依赖的回滚环境。

---

## Task 8：修复前端标签建议、订阅生命周期与 HttpClient 重复注册

**优先级别：** P3；可在后端 P0/P1 完成后做。现有审计纠正：批量组件并非逐键发请求，而是根本没有监听输入值变化更新建议；两个组件都需要统一修复。

**Files:**
- Modify: `webui/src/app/torrents/torrent-edit-tags.component.ts`
- Modify: `webui/src/app/torrents/torrents-bulk-actions.component.ts`
- Modify: `webui/src/app/app.config.ts`
- Create: `webui/src/app/torrents/torrent-edit-tags.component.spec.ts`
- Modify: `webui/src/app/torrents/torrents-bulk-actions.component.spec.ts`
- Create: `webui/src/app/torrents/tag-suggestions.ts`
- Create: `webui/src/app/torrents/tag-suggestions.spec.ts`

**Interfaces:**
- Consumes: `GraphQLService.torrentSuggestTags({ input: { prefix, exclusions } })`、Angular `DestroyRef`、RxJS `debounceTime`/`distinctUntilChanged`/`switchMap`。
- Produces: 新文件 `tag-suggestions.ts` 导出 `const TAG_SUGGESTION_DEBOUNCE_MS = 250` 和工厂 `tagSuggestionStream(control: FormControl<string | null>, destroyRef: DestroyRef, load: (prefix: string, exclusions: string[]) => Observable<readonly string[]>, exclusions: () => string[]): Observable<readonly string[]>`。输入先去除首尾空白，`debounceTime(250)` 后做 `distinctUntilChanged()`，再用 `switchMap` 加载；空字符串仍是合法 prefix（保留打开输入框时展示热门标签的现有行为，初次/聚焦触发一次，不在每个按键重复发送）；过期响应不得覆盖新结果；组件销毁后不得再更新 `suggestedTags`。`app.config.ts` 仅保留一次 `provideHttpClient(withInterceptorsFromDi())`。

### 实施步骤

- [ ] **Step 1：补测试骨架并确认环境。** `webui/node_modules` 当前不存在；执行前运行 `npm ci`（如网络不可用先报告，不修改 lockfile）。为两个组件写测试：用假的 `GraphQLService` 返回可手动 complete 的 Subject；`fakeAsync` + `tick(249)` 断言没有调用，`tick(1)` 后只调用一次；快速输入 `a`,`ab`,`abc` 后只使用最新 prefix 且只产生一个未完成请求；旧请求晚返回不覆盖新响应。
- [ ] **Step 2：写销毁与批量行为测试。** `fixture.destroy()` 后触发输入变化/让已发请求返回，断言无新调用、无错误；批量组件在输入 `newTagCtrl` 改变后经过防抖会刷新建议，且 `selectedItems$` 和输入订阅在销毁后取消。写 `TestBed` 或直接实例化组件并注入假的 `DestroyRef`/服务，避免依赖真实网络。
- [ ] **Step 3：确认红灯。** 运行（确保 Chrome/Chromium 可用并设置 `CHROME_BIN`）：

```powershell
cd webui
npx ng test --no-watch --no-progress --include="src/app/torrents/torrent-edit-tags.component.spec.ts" --include="src/app/torrents/torrents-bulk-actions.component.spec.ts"
```

预期：明确、防抖、取消断言失败；当前编辑组件会逐键请求，批量组件输入时不刷新，且二者未绑定销毁。

- [ ] **Step 4：实现统一的建议流。** 新建 `tag-suggestions.ts` 实现上述工厂并在 `tag-suggestions.spec.ts` 用 `fakeAsync` 固定防抖/切换/销毁语义；两个组件复用。编辑组件保留输入规范化但用 `{ emitEvent: false }` 避免自触发循环；批量组件接入 `newTagCtrl.valueChanges`，add/delete/rename 改变 exclusions 时立即刷新同一流的最新结果。所有流用 `takeUntilDestroyed(destroyRef)`，HTTP 层用 `switchMap` 取消旧观察，不用 `mergeMap` 导致乱序。
- [ ] **Step 5：修复 provider。** 删除 `app.config.ts` 中第二个 `provideHttpClient()`；保留带 `withInterceptorsFromDi()` 的版本，并增加一个轻量配置测试断言只注册一次（或通过拦截器注入测试证明生效）。
- [ ] **Step 6：验证。**

```powershell
npm test -- --no-watch --no-progress
npm run build
npm run lint
```

预期：测试、嵌入式生产构建、lint 全部通过（若既有无关失败，记录基线并只对本任务相关文件证明无新增失败）。同时确认格式化通过或按仓库 Prettier 要求处理改动文件。

- [ ] **Step 7：提交。**

```powershell
git add webui/src/app/app.config.ts webui/src/app/torrents
git commit -m "perf(webui): debounce tag suggestions and clean up subscriptions"
```

---

## Task 9：降低 JSONL 导入的解析与调度开销

**优先级别：** P3；属于吞吐优化，可与 P0/P1 分开安排。

**Files:**
- Modify: `internal/importer/importer.go`
- Modify: `internal/importer/httpserver/httpserver.go`
- Modify: `internal/importer/importer_test.go`
- Create: `internal/importer/httpserver/httpserver_test.go`

**Interfaces:**
- Consumes: `bufio.Reader.ReadBytes('\n')`、现有 `activeImport.Import`/`Drain`/`Close`、`flushLocked`、`persistItems`。
- Produces: 导入仍接受 JSONL（兼容 `\r\n` 与末尾无换行，空行按现行为跳过），但不再逐 rune 拼接；`run` 接收 item 后同步调用 `buffer(item)`（不再每项启 goroutine）；`wg` 仍用于 `Drain` 等到所有已成功提交给 run 的 item 进入/完成缓冲处理；`maxWaitTime` 从第一条待处理项开始计时，不能因持续每 <500ms 来一条而无限延期（到达 `bufferSize` 仍立即 flush）。`Close` 原有的最终 flush 与幂等停止语义保持。新增包内 `func scanItems(r io.Reader, handle func(importer.Item) error) error`；不新增单行或 `/import` 请求体硬上限，`/import` 的暴露由 Task 5 默认关闭，显式开启时由部署文档要求反向代理限制请求体。

### 实施步骤

- [ ] **Step 1：写缓冲等待语义失败测试。** 在 `importer_test.go` 增加 `TestActiveImportFlushesAtMaxWaitDeadline`：`bufferSize` 设大、`maxWaitTime=50ms`，启动后每 20ms Import 一条，持续超过 200ms；用 channel 记录 persist 调用，断言第一批在首个 item 后合理超时窗口（如 150ms，留 CI 余量）内已落盘，而不是被后续输入不断重置计时器。当前 `time.After` 每次循环重建会失败。
- [ ] **Step 2：写 HTTP 解析测试。** 在 `internal/importer/httpserver/httpserver.go` 增加包内 `scanItems(r io.Reader, handle func(importer.Item) error) error`。断言：合法 JSONL 按行解析；`\r\n` 不进入 JSON；最后一行无换行仍处理；空行跳过；一条超过默认 64 KiB 的合法 JSON 行仍能解析；非法 JSON 返回错误且不会继续持久化后续数据。不要用真实 DB，注入内存 importer stub/回调。
- [ ] **Step 3：确认相关红灯。** 运行 `go test ./internal/importer/... -run 'Test(ActiveImportFlushesAtMaxWaitDeadline|ScanItems)' -count=1`；在旧计时逻辑下失败。
- [ ] **Step 4：替换 rune 扫描。** 在 importer HTTP handler 中用 `bufio.Reader.ReadBytes('\n')` 读取请求体并由 `scanItems` 解析，去掉 `bufio.ScanRunes` 和 `currentLine []rune`；保留现有计数响应、每 1000 条进度、每 10000 条 Flush 以及错误状态码语义。若 Task 5 未开启 `/import`，测试仍直接调用 handler；不要在此任务改变鉴权/路由暴露策略。
- [ ] **Step 5：去掉逐项 goroutine并修正计时。** `activeImport.run` 的接收分支直接 `i.buffer(item)`，由单接收循环提供背压；用单个 timer/ticker 管理 maxWait，只在批次开始/提交后重置，避免 `time.After` 每轮分配计时器并不断延期；在 cancellation 与 Close 路径上保留已有锁顺序和 `Drain`/`Close` 测试，不关闭 `itemChan`，避免重现已修复的发送/关闭死锁。确认 `go test -race ./internal/importer` 不报 WaitGroup 误用、数据竞争或 goroutine 泄漏。
- [ ] **Step 6：验证。**

```powershell
go test -race ./internal/importer/... -count=1
```

预期：新测试与既有取消/批量持久化测试全部 PASS。可选增加 `BenchmarkActiveImport`/`BenchmarkScanItems` 记录改动前后 ns/op、allocs/op，仅作为证据，不设跨机器硬阈值。

- [ ] **Step 7：提交。**

```powershell
git add internal/importer
git commit -m "perf(importer): stream JSONL lines and reduce per-item goroutines"
```

---

## 最终验收与发布清单

- [ ] **Diff 复核：** 每个 PR 只包含对应任务文件；不复用/覆盖工作区原有未提交改动；无生成文件手改、无 debug 临时文件、无测试密钥。
- [ ] **Go 单元与竞态回归：**

```powershell
go test ./internal/blocking ./internal/queue/... ./internal/httpserver/... ./internal/gql/... ./internal/database/query ./internal/database/postgres ./internal/importer/... -count=1
go test -race ./internal/blocking ./internal/queue/... ./internal/importer/... -count=1
go vet ./internal/blocking ./internal/queue/... ./internal/httpserver/... ./internal/gql/... ./internal/database/... ./internal/importer/...
```

预期：全部 PASS；任何 skipped 的数据库集成测试必须在交付说明中单列，不能写成已通过。

- [ ] **数据库升级验证（一次性 PostgreSQL）：** 从空库执行全部 goose Up → 种子大表 → 在线迁移期间写入探针 → 验证索引和执行计划 → 验证 GC 兼容行 → 执行 Down 往返（仅测试库）。记录数据库版本（建议同时验证 PostgreSQL 16 与当前 18）和结果。
- [ ] **前端验证：** `cd webui; npm ci; npm test -- --no-watch --no-progress; npm run build; npm run lint` 全部通过；`git diff --exit-code -- package-lock.json` 确认 `npm ci` 未意外修改锁文件。
- [ ] **可观察性：** 合并前为 blocking flush 失败/自动重排、queue 重试耗尽、HTTP Serve 异常、连接池等待/使用率添加可检索日志或指标（若已有指标则复用，不新增重复体系）；上线后观察至少一个 GC 周期与一个队列重试窗口。
- [ ] **发布顺序：** PR-1（P0）先合并；PR-2 稳定后发布 PR-3 安全默认值并在升级说明写明恢复旧行为的配置；数据库 PR-4 先迁移后滚动应用；PR-5 独立发布。
- [ ] **回滚预案：** Task 1/2 可直接回退对应提交（数据库结构无依赖）；Task 3/4 可通过配置放宽上限，但不得永久移除硬上限；Task 5 回滚会恢复不安全默认，优先通过配置而非回滚代码；Task 7 回滚应用时保留新列与索引，不立即执行 Down；Task 6/8/9 可独立回退。

## 明确不在本次范围

- 不在此计划中实现账号、会话、RBAC、多租户或 GraphQL 字段级授权；这些需要单独的安全设计。Task 5 只把默认暴露面收窄到本机并让高风险组件显式 opt-in，远程访问应置于受认证的反向代理/VPN 后。
- 不升级 Go、Angular、gqlgen 或数据库大版本；不重构 DHT crawler/classifier 的整体架构。
- 不把历史审计报告中与当前分支不匹配的“逐条 EXISTS/INSERT”“cache.service”等条目纳入修复；当前爬虫写入已是批处理。若未来升级到另一分支，需要重新对照源码建立审计基线。
- 本计划不会自动执行 `git commit`/`git push`、发布容器、迁移真实库或修改生产配置；这些动作必须由执行者在获得维护者授权后逐项进行。
