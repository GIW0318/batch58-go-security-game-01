# batch58-go-safety-auth-21

模块路径：`gsb/batch58-go-safety-auth-21`
包名：`task`
实现文件：`authenticator_fleet_keeper.go`
用例目录：`tests/`

## 题面

账号安全中心的硬件凭据更换接连出错：旧凭据在新凭据尚未激活时就被标为退役，持有人被挡在账号外；两名管理员同时对仅剩的两枚凭据各发一条移除请求，两条都成功，账号最后没有可用凭据；一次移除已成功，重放同一请求编号却按凭据已退役再报错，重复回放中断。需要在模块 gsb/batch58-go-safety-auth-21 的文件 authenticator_fleet_keeper.go 中实现包名 task、核心类型 AuthenticatorFleetKeeper 的凭据集合管理器：账号登记多枚认证凭据，用替换许可完成新旧交接，并保证始终留有可用凭据。

公开接口：
NewAuthenticatorFleetKeeper(cfg FleetConfig) (*AuthenticatorFleetKeeper, error)
Config() FleetConfig
SetNow(now time.Time)
EnrollAuthenticator(accountID, authenticatorID, kind, requestID string) (AuthenticatorRecord, error)
BeginReplacement(accountID, oldAuthenticatorID, newAuthenticatorID, newKind, requestID string) (ReplacementPermit, error)
ConfirmReplacement(permitID, authenticatorID, activationCode, requestID string) (AuthenticatorRecord, error)
CancelReplacement(permitID, requestID string) (ReplacementPermit, error)
RemoveAuthenticator(accountID, authenticatorID, requestID string) error
AuthenticatorInfo(accountID, authenticatorID string) (AuthenticatorRecord, bool)
PermitInfo(permitID string) (ReplacementPermit, bool)
Fleet(accountID string) []AuthenticatorRecord
FleetStats() FleetStats
SweepExpiredPermits() int
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 账号、凭据、类别与请求编号都非空，空值返回 ErrInvalidRequest；标识在账号内唯一，重复登记返回 ErrAuthenticatorExists。
2. 活跃与待退役凭据合计不得超过账号上限，达到上限时登记返回 ErrFleetLimit 且已有记录不变；已退役标识永久保留，重新登记返回 ErrAuthenticatorRetired。
3. 每个状态变更都带请求编号：重复提交返回首次成功结果且不重复生效，同编号配不同参数返回 ErrRequestConflict；成功结果在后续状态改变后重放仍返回首次结果。
4. BeginReplacement 要求旧凭据存在且活跃、新标识未登记且与旧标识不同、新类别非空；旧凭据转入待退役，返回待处理许可、许可编号与激活码，到期时刻为当前加存活时长。
5. 同一账号同时只能有一张待处理许可；已有未到期许可时再次受理返回 ErrReplacementPending，旧凭据已退役返回 ErrAuthenticatorNotActive，未知旧凭据返回 ErrAuthenticatorNotFound。
6. ConfirmReplacement 按固定顺序判定：许可存在、仍待处理、未到期、新标识与许可一致、激活码一致、新标识仍未被占用；失败按序返回 ErrPermitNotFound、ErrPermitClosed、ErrPermitExpired、ErrPermitMismatch、ErrActivationRejected、ErrAuthenticatorExists。
7. 确认成功须一步完成三件事：新凭据以活跃状态加入集合、旧凭据转退役并记录时刻、许可转为已确认；任一步失败不得留下部分结果，旧凭据保持待退役，许可保持待处理。
8. CancelReplacement 只对待处理且未到期的许可生效：许可转为已取消，旧凭据回到活跃并推进账号代际；已关闭许可返回 ErrPermitClosed，未知许可返回 ErrPermitNotFound；取消后可再次发起替换。
9. RemoveAuthenticator 只能移除活跃凭据；未知凭据返回 ErrAuthenticatorNotFound，待退役凭据返回 ErrReplacementPending，已退役凭据返回 ErrAuthenticatorNotActive；移除后须留一枚活跃凭据，否则返回 ErrLastAuthenticator 且状态不变。
10. 到期许可不得阻塞账号：到期许可在后续受理、确认、取消、移除或显式清扫时转为已过期并释放旧凭据回活跃；SweepExpiredPermits 返回本次回收数，重复清扫返回 0。
11. Fleet 按凭据标识升序返回账号全部记录，含退役记录；AuthenticatorInfo 与 PermitInfo 返回副本，外部改写不影响内部，未知标识返回 false；FleetStats 汇总账号数、活跃、待退役、已退役与待处理许可数。
12. 快照覆盖配置、时钟、账号代际、全部凭据记录、替换许可与请求编号结果；恢复后待退役状态、许可到期时刻、退役墓碑与请求重放结论保持一致；损坏或不自洽快照返回 ErrBadSnapshot，现有状态不变。

硬约束：确认替换与移除在同一互斥区内完成，不同编号的并发确认只有一个成功（并发/原子）；取消与到期回收把旧凭据回滚为活跃，失败不留部分迁移（恢复/回滚）；许可到期与代际严格推进，退役标识不可复用（幂等/顺序）；活跃凭据与待处理许可有硬上限（上限/预算）；快照恢复保留代际、墓碑与请求结论（快照/恢复）。

请交回并发确认胜负、取消后的凭据状态，以及恢复后再次确认的退役记录。

## 运行方式

```bash
go test ./...
```
