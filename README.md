# batch58-go-safety-net-02

模块路径：`gsb/batch58-go-safety-net-02`
包名：`task`
实现文件：`quic_path_migration_guard.go`
用例目录：`tests/`

## 题面

一条长连接在移动终端从 Wi-Fi 切换到蜂窝网络后出现两种异常：旧地址仍在收包，新地址却被直接当成迁移目标；服务端还在没有完成地址验证的候选路径上持续发送，缺少反放大防护，发送量被放大到收到字节的数倍。更糟的是，两次迁移之间的连接标识序号会回退，未完成的数据包被误判为旧连接。运维人员只能看到迁移成功后的新地址，无法判断候选路径是否真的完成了往返验证。范围是 gsb/batch58-go-safety-net-02 的 quic_path_migration_guard.go，核心类型为 QuicPathMigrationGuard，负责一条会话内候选路径的登记、地址验证、反放大预算、活动路径切换与连接标识轮换。构造用 NewQuicPathMigrationGuard(cfg PathGuardConfig)，主要接口包括 OpenPath(pathID, address string) (PathState, error)、ProbePath(pathID, challenge string) (PathProbe, error)、ValidatePath(pathID, challenge string) (PathState, error)、Migrate(pathID string) (PathState, error)、RecordReceived(pathID string, n int64) error、RecordSend(pathID string, n int64) error、SendBudget(pathID string) (int64, error)、RetirePath(pathID string) (bool, error)、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 路径标识与地址都不能为空；重复标识返回 ErrPathExists；登记数达到 MaxOpenPaths 后新登记返回 ErrPathLimit。新路径状态为 probing，连接标识序号从 1 起只增不减。
2. 全连接同一时刻只允许一个待验证探测；已有探测未结束时，对任意路径再探测都返回 ErrProbePending。挑战按摘要保存，不回显明文，到期时刻为当前模块时钟加 ProbeTTL。
3. 校验只接受 probing 路径上唯一未消费的挑战；挑战不匹配返回 ErrChallengeMismatch 并立即消费该挑战，再次使用返回 ErrProbeMissing。
4. 到达 ProbeTTL 的同一时刻即视为过期，校验返回 ErrProbeExpired，路径仍为 probing，可以重新探测；只有成功校验才置为 validated 并记录校验时刻。
5. 迁移只接受 validated 路径；probing 路径返回 ErrNotValidated，当前活动路径返回 ErrAlreadyActive；成功迁移次数受 MaxMigrationAttempts 限制，达到后返回 ErrMigrationLimit 且活动路径不变。
6. 迁移成功时旧活动路径回落为 validated 待命，不退役也不删除；新活动路径获得更大的连接标识序号，序号不得复用。
7. 未验证路径的发送上限等于已收字节乘 AmplificationFactor；正好等于上限允许，超过一个字节即整笔拒绝并返回 ErrAmplificationBudget，发送计数不增加。
8. 已验证路径不受反放大上限约束，SendBudget 返回 -1；未验证路径返回剩余额度。收到与发送字节必须为正，否则返回 ErrInvalidBytes。
9. 退役只作用于非活动路径：活动路径返回 ErrActivePath，不存在的路径返回 false 与 nil。退役带待验证探测的路径时必须一并释放全局探测名额，使其他路径可以立刻探测；退役后的标识不再出现在快照中，也不能通过旧标识重新登记。
10. 快照保存全部路径的地址、状态、收发计数、连接标识序号、探测摘要与探测绝对到期时刻；恢复后活动路径保持活动，待验证探测仍占名额。快照损坏、版本不符或状态矛盾返回 ErrBadSnapshot，且原状态不变。
11. 登记、探测、校验、迁移、计数与退役在同一把锁内完成；并发迁移同一路径只能有一个成功，其余返回 ErrAlreadyActive；所有时间判断只看 SetNow 设置的模块时钟。

验收：实现后本地构建、静态检查与测试应全部通过，不得修改测试、跳过或按固定输入写死，也不得依赖真实网络、系统时钟或外部服务。交回路径迁移记录、发送额度核算结果和快照恢复后的探测名额占用情况。

## 运行方式

```bash
go test ./...
```
