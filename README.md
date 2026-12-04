# batch58-go-safety-auth-20

模块路径：`gsb/batch58-go-safety-auth-20`
包名：`task`
实现文件：`recovery_code_sheet.go`
用例目录：`tests/`

## 题面

登录后台的备用恢复码在第二次登录时仍然有效：同一串代码先核销成功，几分钟后再次提交又建立了一个会话；另一个用户重新签发整页代码后，旧页剩下的代码仍能登录，直到全部用完才失效。更奇怪的是，某个账号整页撤销后，剩余代码还能核销一次；审计里只看到核销次数和代码数量对不上。范围是模块 `gsb/batch58-go-safety-auth-20` 的文件 `recovery_code_sheet.go`，包名 `task`，核心类型 `RecoveryCodeSheet`，负责整页签发、代码核销、剩余查询、整页撤销、视图查询和快照恢复。

公开接口：
NewRecoveryCodeSheet(cfg SheetConfig) *RecoveryCodeSheet
Config() SheetConfig
Issue(userID string, count int) (CodeSheet, error)
Consume(userID, code string) (ConsumeResult, error)
Remaining(userID string) (int, error)
Revoke(userID string) (int, error)
Lookup(userID string) (SheetView, bool)
CodeCount(userID string) int
SheetCount() int
Stats() SheetStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 签发要求用户标识非空，代码数量在一到配置上限之间，否则返回 ErrInvalidCount；用户标识为空返回 ErrInvalidUser；跟踪用户数达到上限返回 ErrUserLimit；同一用户只有一页当前代码，重复签发即换代。
2. 签发返回的明文代码只在本次结果中出现，页内代码互不重复且非空；台账只保存代码摘要与已用标记，不保存明文；页代从一递增，撤销后再签发继续递增，绝不回落。
3. 每个用户只有当前一代代码可核销；代码带页代前缀，前缀无法解析返回 ErrCodeInvalid，页代与当前页不一致返回 ErrStaleCode，不论旧代码是否用过。
4. 用户不存在返回 ErrUserNotFound；整页已撤销返回 ErrSheetRevoked；当前页剩余为零返回 ErrSheetExhausted；这些判断先于代码比对，撤销状态优先于已用与过期。
5. 代码与当前页摘要不匹配返回 ErrCodeInvalid；匹配但已用返回 ErrCodeUsed；两种情况都不改变剩余数量，也不产生会话。
6. 未用代码核销成功：标记已用、剩余减一，返回页代、剩余数量与告警标记；告警标记为剩余小于等于配置告警线，剩余为零时仍为真。
7. 同一代码并发核销只能有一个成功，其余为 ErrCodeUsed；不同代码并发核销各自成功，剩余数量按成功次数递减，不能出现负数。
8. 整页撤销把当前页置为已撤销并返回撤销前剩余数量；重复撤销返回零且保持已撤销；撤销不删除历史页代，也不恢复任何代码。
9. 视图查询返回页代、总数、剩余、已用、状态与告警标记；状态在剩余为零且未撤销时为已用尽，撤销后为已撤销；未知用户返回 false。
10. 代码数量返回当前页总数，页数量返回跟踪过的用户数；统计返回用户数、活跃页数与已撤销页数，已用尽的页不计入活跃。
11. 签发、核销、撤销与剩余数量更新必须在同一临界区完成；签发新一代与旧代码核销竞争时，旧代码一律按过期拒绝，不能在新页上生效。
12. 快照包含每个用户的页代、代码摘要、已用标记与撤销状态，不含明文；恢复后已用仍已用、撤销仍撤销、剩余一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一代码核销原子完成（并发/原子）；签发换代使旧页代码立即失效（幂等/顺序）；单页代码数与跟踪用户数有上限（上限/预算）；快照按摘要整体恢复且不复活已撤销页（快照/恢复）。

交付时给出同一代码并发核销的成功数、换代后旧代码与撤销后剩余代码的拒绝结果，以及恢复后已用代码再次提交的结论；所有随包检查通过，不得按固定输入写死结论。

## 运行方式

```bash
go test ./...
```
