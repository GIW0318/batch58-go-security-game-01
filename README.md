# batch58-go-safety-auth-17

模块路径：`gsb/batch58-go-safety-auth-17`
包名：`task`
实现文件：`recovery_trustee_quorum.go`
用例目录：`tests/`

## 题面

账号找回改用受托人确认后出现多处不一致：同一位受托人重复提交确认，确认数被算成两次，案子提前达到所需人数；受托人被替换后，替换前的那次确认仍然留在计数里；已经超过确认时限的案子在补录确认时又被改回待确认。需要在模块 `gsb/batch58-go-safety-auth-17` 的文件 `recovery_trustee_quorum.go` 中实现包名 `task`、核心类型 `RecoveryTrusteeQuorum` 的受托人确认守卫：开案、登记确认、撤回确认、替换受托人、取消案件、到期收口，并按去重后的人数一次性判定是否达到所需人数。

公开接口：
NewRecoveryTrusteeQuorum(cfg QuorumConfig) *RecoveryTrusteeQuorum
Config() QuorumConfig
SetNow(now time.Time)
OpenCase(req CaseRequest) (RecoveryCase, error)
Vouch(req VouchRequest) (VouchReceipt, error)
WithdrawVouch(caseID, trusteeID string) error
ReplaceTrustee(caseID, oldTrustee, newTrustee string) error
CancelCase(caseID string) error
CaseStatus(caseID string) (RecoveryCase, error)
VouchCount(caseID string) int
PendingForSubject(subjectID string) int
SweepExpired() int
CaseCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 开案要求案件标识、主体标识、证据摘要非空；受托人 2 到配置上限个且不含主体本人；所需人数不少于 2 且不超过受托人数；结构不合法返回 `ErrInvalidCase`，受托人重复返回 `ErrTrusteeDuplicate`，案件标识重复返回 `ErrCaseExists`。
2. 同一主体的待确认案件数达到上限时拒绝开案并返回 `ErrSubjectLimit`；已批准、已过期、已取消的案件不占该名额。
3. 开案成功返回待确认案件，截止时刻等于当前时刻加确认窗口；调用方修改返回的受托人切片不得影响内部记录。
4. 确认顺序固定：未知案件返回 `ErrCaseNotFound`；已到截止时刻返回 `ErrCaseExpired` 并把案件转为已过期；已取消返回 `ErrCaseCancelled`；已批准返回 `ErrCaseClosed`；受托人不在名单返回 `ErrTrusteeUnknown`；同一受托人已确认返回 `ErrAlreadyVouched`；同一断言标识在本案已用过返回 `ErrAssertionReused`。
5. 通过校验的确认记入案件，回执给出当前去重确认数；去重确认数达到所需人数的同一步把案件置为已批准，写入批准时刻并分配唯一的恢复凭据编号，不允许出现批准后再追加确认的中间态。
6. 撤回确认只在待确认案件可用；受托人没有有效确认返回 `ErrVouchNotFound`；撤回后该受托人可以再次确认，但必须使用新的断言标识，旧断言标识仍视为已用。
7. 替换受托人只在待确认案件可用；旧受托人必须在名单中，新受托人不能已在名单中、不能是主体本人；替换会把旧受托人的有效确认一并移除，同时换上新的受托人。
8. 取消只对待确认案件生效，取消后案件为终态；已批准案件取消返回 `ErrCaseClosed`；已取消案件再次取消返回 `ErrCaseCancelled`。
9. 到期收口只处理已到截止时刻且仍在待确认的案件，返回收口数量；已批准案件不因截止时刻过去而改变结论；同一批案件重复收口返回零。
10. 批准后案件冻结：确认、撤回、替换、取消都返回 `ErrCaseClosed`；案件状态与恢复凭据编号保持不变。
11. 并发提交的确认按临界区串行判定，去重后的人数达到所需人数时只有一个请求能触发批准；其余请求看到已批准并返回 `ErrCaseClosed`。
12. 快照覆盖案件、受托人名单、已用断言标识、确认与撤回状态、截止与批准时刻、恢复凭据编号；恢复后待确认仍待确认、已批准仍已批准，损坏载荷返回 `ErrBadSnapshot` 且现有内容不变。

硬约束：确认去重与批准判定同一步完成（并发/原子）；同一断言标识一次性、案件状态单向（幂等/顺序）；受托人数与待确认案件数有上限（上限/预算）；快照恢复保留确认集合与批准结论（快照/恢复）。交付时给出重复确认、替换后计数与到期补录三组输入下的错误码和最终确认数。

## 运行方式

```bash
go test ./...
```
