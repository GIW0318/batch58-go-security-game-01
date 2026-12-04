# batch58-go-safety-auth-08

模块路径：`gsb/batch58-go-safety-auth-08`
包名：`task`
实现文件：`authenticator_counter_guard.go`
用例目录：`tests/`

## 题面

同一账号的两次登录在几乎相同的时刻完成，服务端却给出相反结论：一次进入会话，另一次也被判为合法并通过；事后核对发现，认证器上报的签名计数器比上一次更小，而凭据仍停留在可用状态。另一个现象出现在只报告零值的认证器上：登记时声明不支持计数，实际断言却送来了非零计数，系统既没有拒绝也没有留下记录。范围是 gsb/batch58-go-safety-auth-08 的 authenticator_counter_guard.go，包名 task，核心类型 AuthenticatorCounterGuard，负责凭据登记、断言校验、回退隔离、凭据退役与整体快照恢复。

公开接口：NewAuthenticatorCounterGuard(cfg GuardConfig) *AuthenticatorCounterGuard；Config() GuardConfig；SetNow(now time.Time)；Register(reg Registration) (CredentialRecord, error)；Authenticate(ev Assertion) (AssertionVerdict, error)；Lookup(credentialID string) (CredentialRecord, bool)；Quarantine(credentialID, reason string) (bool, error)；Retire(credentialID string) bool；CredentialCount() int；ActiveCount(userID string) int；QuarantinedCount() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 凭据标识、用户、依赖方标识都必须非空，任一为空返回 ErrInvalidRequest；凭据标识在整个模块内唯一，重复（含已隔离、已退役）返回 ErrCredentialExists；登记成功状态为 active，登记时刻取 SetNow 的当前值。
2. 声明不支持计数的凭据在登记时携带非零计数器返回 ErrCounterUnsupported；支持计数的凭据允许从零开始登记；同一凭据重复登记不会消耗任何名额。
3. 断言判定顺序固定：未知凭据返回 ErrCredentialNotFound；已退役返回 ErrCredentialRetired；已隔离返回 ErrCredentialQuarantined；用户或依赖方不符分别返回 ErrUserMismatch 与 ErrRPIDMismatch，且不得改变凭据状态。
4. 支持计数的凭据，除第 5 条的连续零值情形外，新计数必须严格大于已存计数；相等或更小即判定为回退，凭据立刻转入隔离并返回 ErrCounterRegression，回退值不写入。
5. 支持计数但连续两次断言都报告零，视为计数器尚未生效，断言通过且计数保持为零；一旦已有非零计数，再出现零仍按回退处理。
6. 不支持计数的凭据只接受零计数；非零返回 ErrCounterUnsupported，该次拒绝不改变凭据状态。
7. 同一凭据的计数比较与状态迁移必须原子完成：两个同计数的并发断言只能有一个通过，另一个得到回退结论，最终凭据处于隔离态。
8. Quarantine 要求原因非空，未知凭据返回 ErrCredentialNotFound；active 转 quarantined 返回 true，重复隔离或已退役返回 false；Retire 对未知或已退役返回 false。
9. 每个用户未退役的凭据数量受 MaxCredentialsPerUser 限制，达到上限返回 ErrUserCredentialLimit，不得驱逐已有凭据；已退役凭据不占名额。
10. ActiveCount 只统计 active，QuarantinedCount 统计全部隔离凭据，CredentialCount 统计所有状态；Lookup 返回副本，调用方修改不得影响内部记录。
11. 快照覆盖凭据的全部字段与绝对时间；恢复后 active 仍 active、隔离仍隔离、计数与隔离原因不丢失，且已隔离凭据不能通过恢复复活。
12. 恢复空载荷或结构损坏返回 ErrBadSnapshot，原有内容保持不变；恢复是整体替换而不是逐条合并；恢复失败后所有计数与上限判断保持原样。

硬约束：计数比较与隔离迁移必须原子完成（并发/原子）；每个用户的未退役凭据数量有上限且不得驱逐（上限/预算）；快照按绝对时刻整体恢复且隔离结论不可逆（快照/恢复）。交付时给出同一凭据两次同计数断言的并排结论，以及隔离前后 ActiveCount 与 QuarantinedCount 的变化。

## 运行方式

```bash
go test ./...
```
