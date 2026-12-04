# batch58-go-safety-auth-14

模块路径：`gsb/batch58-go-safety-auth-14`
包名：`task`
实现文件：`recovery_code_book.go`
用例目录：`tests/`

## 题面


同一账号补发新一册认证恢复码后，旧册里尚未使用的码仍能建立恢复会话；两个入口几乎同时提交同一枚码，两边都拿到成功结果并各自建立了独立会话；错误码连续提交十几次也没有被拦下。排查发现恢复凭据没有按账号维护代际，核销只看码是否存在于任意一册，失败次数也没有整册预算。请在模块 `gsb/batch58-go-safety-auth-14` 的文件 `recovery_code_book.go` 中实现包名 `task`、核心类型 `RecoveryCodeBook` 的恢复码账本：每账号同一时刻只有一册有效，码只存摘要，核销与尝试预算按册结算。

公开接口：
NewRecoveryCodeBook(cfg CodebookConfig) *RecoveryCodeBook
Config() CodebookConfig
SetNow(now time.Time)
IssueBook(accountID string, count int) (BookIssue, error)
Status(accountID string) (BookStatus, bool)
LookupBook(accountID string, generation int) (BookStatus, bool)
Remaining(accountID string) int
Generation(accountID string) int
Redeem(accountID, code string) (RedeemResult, error)
AttemptsLeft(accountID string) int
RevokeBook(accountID string) int
SweepExpired() int
AccountCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 账号标识为空、册内码数小于一或超过配置的每册上限，一律返回 ErrInvalidRequest；每册尝试上限或存活期非正返回 ErrInvalidRequest，且不得留下半册。
2. 首次签发代际为一，之后每次重签代际严格加一；签发结果只在这一步返回明文码列表，账本只保存每枚码的摘要，任何状态查询都不回显明文。
3. 新册签发成功后旧的有效册立即变为已替换，旧码不能再核销；按代际查询旧册仍能看到该册总码数、未用码数与已消耗尝试数。
4. 核销先按账号定位最新一册：没有册返回 ErrNoActiveBook，已撤销返回 ErrBookRevoked，当前时刻到达或超过到期时刻返回 ErrBookExpired 并把该册置为已过期。
5. 码为空返回 ErrInvalidRequest 且不消耗尝试；码与任何未用摘要都不匹配返回 ErrCodeRejected 并消耗一次尝试；已核销码再次提交返回 ErrCodeConsumed，同样消耗一次尝试。
6. 尝试预算用尽后，即使提交正确码也返回 ErrAttemptsExhausted，直到重签新册才恢复；核销成功不返还已消耗的尝试次数。
7. 核销成功把该码置为已核销并返回一基序号与剩余码数；剩余码数只统计最新册中尚未核销的码，旧册码不计入。
8. 同一枚码的并发核销只能有一个成功，其余调用返回 ErrCodeConsumed；签发、核销与撤销在同一步完成，不允许出现两个成功会话。
9. RevokeBook 只撤销最新有效册，返回被作废的未用码数；已撤销或已替换册再撤销返回零，已核销码不重复计数。
10. SweepExpired 只把到期的有效册置为已过期并返回册数，已撤销与已替换册不参与；到期后迟到核销只能得到过期结论。
11. 快照覆盖账号、代际、全部码摘要与核销标记、已消耗尝试数、状态和绝对到期时刻；恢复是整体替换，恢复后待用码仍待用、已核销码不可复活，到期时刻不得重置。
12. 恢复损坏或空载荷返回 ErrBadSnapshot 且现有账本保持不变；所有时间只来自 SetNow，不读系统时钟。

硬约束：单码核销与建立恢复会话同一步完成（并发/原子）；每册尝试次数有上限且成功核销不返还（上限/预算）；代际只增不减，旧册不可回退（幂等/顺序）；快照按绝对到期时刻整体恢复（快照/恢复）。交付时给出两代并存时旧码的核销结论、同一码并发核销的胜负，以及预算耗尽前后正确码的结论。


## 运行方式

```bash
go test ./...
```
