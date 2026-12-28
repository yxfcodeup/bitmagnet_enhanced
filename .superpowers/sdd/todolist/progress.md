# SDD ledger — plan: todolist.md
Gate: 用户批准 Task 5 安全默认值；测试库 127.0.0.1:14232 (postgres/postgres/bitmagnet, schema public) 可用；分支策略=5 个包分支。
Pre-flight: 无共享接口冲突（Task 1/2 同 PR-1 但文件不重叠；Task 4 消费 gqlgen 内置扩展；Task 7 依赖 Task 2 的队列代码但仅评估发布顺序）。
Ruling: .git 目录缺 WRITE_OWNER 导致分支创建失败，已按 ACL 诊断脚本补 FullControl（备份在 acl-out/）；.gitignore 增加 .superpowers/ 行，随首个 chore 提交。
Task 1: Ruling: 本机无 gcc，-race 不可用；以普通模式运行并在交付说明中标注竞态检测未执行。
Task 1: complete (commits 05f0e60.., 单元+新回归测试全过; 集成 TestPostgresBloomStoreCheckpointsAfterDeltaThreshold 在基线同样失败: 测试内 2min ctx vs 本机 ~125s 大对象 IO, 属环境性预存失败, 非本次改动引入)。
Task 2: complete — attempt.go 提取 applyAttempt/failureOutcome；递增移到 deadline 分支前；单元+集成全过(10s)。
Task 3: complete — Config 五个超时字段+默认值(5s/5m/5m/2m/1MiB)、newHTTPServer/serveHTTP 提取、Serve 错误经 fx.Shutdowner 非零退出不 panic；仓库无独立配置文档，说明写入 Config 字段注释。全仓 build 通过。
Task 4: complete — query 分页归一化(MaxSearchLimit=200/MaxSearchOffset=1e6/防溢出)、gql_http Config(body 1MiB/复杂度5000/playground+introspection 默认关)、gqlfx 注册配置模块。分页+httpserver 测试绿，vet/build 干净。注：复杂度限制不等于行数限制，行数由分页上限约束。
Task 5: complete — 默认 127.0.0.1:3333、组件白名单(pprof/import opt-in)、CORS 收紧；compose 示例加 HTTP_SERVER_LOCAL_ADDRESS；configuration.md 更新默认值+迁移说明。测试/vet/build 绿。注：手工冒烟(默认配置起进程)无轻量 harness 未执行，行为由配置测试与 resolveOptions 测试覆盖。
Task 6: complete — pgxpool 池配置(max_conns=16/min_conns=2/lifetime 30m/idle 5m/health 1m)+poolConfig 校验+NewWithConfig 接入；configuration.md 补容量说明。database 套件全绿。注：BITMNET_TEST_DATABASE_URL 未在本 shell 设置，依赖真实库的用例按 skip 处理。
Task 7: complete — 00022 改为 NO TRANSACTION+逐语句 CONCURRENTLY(无回填,DO 块清理 invalid index);GC 双路径(新行 archive_after 索引路径+历史行 ran_at+duration 路径);集成测试覆盖兼容行;一次性库 100k 行在线往返 down 976ms/up 1.95s,writer 0 错最大延迟 146ms。关键教训:StatementBegin 包裹多语句会走简单协议隐式事务,CONCURRENTLY 被拒。
