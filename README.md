# batch58-go-safety-auth-05

模块路径：`gsb/batch58-go-safety-auth-05`
包名：`task`
实现文件：`passphrase_history_guard.go`
用例目录：`tests/`

## 题面

登录口令改完之后，旧口令仍能通过校验；某个租户把历史深度调成零，最近用过的口令立刻可以重新设置；同一个变更请求因为网络重复提交被执行两次，代号从一跳到三，已绑定的会话却没有清空；审计还看到失败尝试没有计入预算，锁定形同虚设。范围是 gsb/batch58-go-safety-auth-05 的 passphrase_history_guard.go，包名 task，核心类型 PassphraseHistoryGuard，负责登录口令变更的策略收窄、历史摘要、尝试预算与会话失效。

公开接口：
NewPassphraseHistoryGuard(cfg GuardConfig) *PassphraseHistoryGuard
SetNow(now time.Time)
SetGlobalPolicy(p Policy) error
SetTenantPolicy(tenant string, p Policy) error
EffectivePolicy(tenant string) (Policy, error)
Change(req ChangeRequest) (ChangeResult, error)
Verify(tenant, subject, passphrase string) (VerifyResult, error)
Generation(tenant, subject string) (int, bool)
Locked(tenant, subject string) bool
Unlock(tenant, subject string) error
BindSession(tenant, subject, sessionID string) error
SessionCount(tenant, subject string) int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 全局与租户策略逐项取严：最小长度取大、历史深度取大、四个字符类要求取或、有效期取较短的正值；租户策略不能放宽全局。
2. 策略字段不得为负、租户标识非空，否则返回 ErrInvalidPolicy；有效策略的历史深度不得超过配置上限。
3. 变更要求租户、主体、请求标识与新口令都非空，否则返回 ErrInvalidRequest；空白请求不得创建主体。
4. 新口令要满足最小长度与字符类要求，否则返回 ErrPolicyViolation，并且不写历史、不推进代号。
5. 主体首次变更的期望代号为零，成功后代号为一；已登记主体的期望代号必须等于当前代号，否则返回 ErrConcurrentChange。
6. 新口令不得等于当前口令或历史深度内的任一历史口令，否则返回 ErrPassphraseReused；历史只保存摘要并按最近优先保留，深度为零时不保留历史。
7. 变更成功才推进代号、重置失败尝试、写入新的到期时刻并清空该主体的全部会话；返回清空的会话数，旧会话在变更提交的同一刻失效。
8. 同一请求标识与同一新口令重放返回最初结果，不推进代号也不追加历史；同一请求标识换口令返回 ErrRequestConflict。
9. 被策略或历史拒绝的变更不占用历史名额、不推进代号；同一请求标识在后续成功变更之后重现，仍返回最初结果。
10. 校验时未知主体返回 ErrUnknownSubject；连续失败达到配置上限后主体锁定，锁定期间正确口令也返回 ErrSubjectLocked；解锁只清空锁定与尝试计数，不改变代号、历史与到期。
11. 口令到达到期时刻后校验返回 ErrPassphraseExpired，必须重新变更；变更后按新的当前时刻重算到期。
12. 快照保存策略、主体摘要、历史、代号、到期、尝试、锁定、会话与请求回执；恢复后请求回执仍有效，重放不会追加历史；损坏载荷返回 ErrBadSnapshot 且原状态不变。

硬约束：变更的校验、写入与代号推进必须原子（并发/原子）；同一请求标识幂等，代号只增不减（幂等/顺序）；历史深度与失败尝试受上限约束（上限/预算）；快照恢复保留历史与回执（快照/恢复）。

交付时给出一次口令变更前后的代号、历史命中结果与会话失效数，以及同一请求标识重放两次的返回差异。验收以口令变更前后的代号、历史命中与会话失效数为准。

## 运行方式

```bash
go test ./...
```
