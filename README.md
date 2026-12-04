# batch58-go-safety-auth-10

模块路径：`gsb/batch58-go-safety-auth-10`
包名：`task`
实现文件：`trustee_recovery_quorum.go`
用例目录：`tests/`

## 题面

账号恢复在没有达到约定人数时被放行，同一名受托人的重复批准被计成两票，撤销一名受托人后案件仍按撤销前的票数完成，最后同一案件签发了两个恢复授予。请实现 `gsb/batch58-go-safety-auth-10` 的文件 `trustee_recovery_quorum.go`，包 `task`，核心类型 `TrusteeRecoveryQuorum`：恢复对象预先配置受托人与法定人数，案件在限期内逐人批准，达到人数后只签发一次恢复授予。

公开接口：
NewTrusteeRecoveryQuorum(cfg Config) *TrusteeRecoveryQuorum
Config() Config
SetTick(tick uint64) error
CurrentTick() uint64
SetTrustees(subject string, trustees []string, threshold int) error
Trustees(subject string) (TrusteeSet, bool)
RevokeTrustee(subject, trusteeID string) (int, error)
OpenCase(subject, reason string) (CaseView, error)
Approve(caseID, trusteeID string) (ApprovalState, error)
Cancel(caseID, actor string) error
Complete(caseID, credentialFingerprint string) (Grant, error)
Case(caseID string) (CaseView, bool)
Grant(grantID string) (Grant, bool)
ActiveGrants(subject string) []Grant
Stats() QuorumStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置包含受托人上限、同时进行案件上限与案件窗口步数；任一上限非正时返回 ErrInvalidConfig。
2. SetTrustees 要求恢复对象非空、受托人标识非空且去重后不少于三人、人数不超过上限、法定人数在二人到人数之间；否则分别返回 ErrInvalidSubject、ErrInvalidTrustees、ErrTrusteeLimit 或 ErrThreshold。受托人集合按标识升序保存，每次设置都推进代际。
3. 受托人集合整体重设会让该对象所有未结案件立即作废；案件记录开启时的代际，代际不匹配的批准与完成返回 ErrCaseStale。
4. OpenCase 要求已配置受托人且理由非空，未配置返回 ErrNoTrustees，空理由返回 ErrInvalidCase；同一对象已有未结案件返回 ErrCaseActive，进行中案件总数达到上限返回 ErrCaseLimit。
5. 案件开启时固定到期步为当前步加窗口，法定人数取开启时的受托人配置；之后修改配置不影响该案件已固定的到期步与人数，但整体重设会让案件作废。
6. Approve 只接受当前受托人，非受托人返回 ErrNotTrustee；同一受托人对同一案件重复批准是幂等的，批准集合与计数不增加。
7. 批准人数达到法定人数后案件转为已批准；未达人数时 Complete 返回 ErrQuorumNotMet，已完成、已取消、已过期或已作废的案件分别返回对应终态错误。
8. RevokeTrustee 撤销单个受托人时，从该对象所有未结案件中撤回此人的批准；批准数跌破法定人数时案件退回未批准状态，返回受影响的案件数。撤销会导致法定人数无法满足时返回 ErrQuorumUnreachable。
9. Complete 在已批准且未过期时签发一个恢复授予，记录新的凭据指纹与当前步；完成与授予签发在同一临界区，同一案件并发完成只能产生一个授予，其余返回 ErrCaseClosed。
10. 完成或取消后的案件不得再次批准或完成；Cancel 只允许恢复对象本人或现任受托人调用，取消不签发授予。
11. 快照覆盖配置、逻辑步、受托人配置与代际、案件状态与批准集合、恢复授予与计数；恢复是整体替换，未结案件保持未结、批准集合与到期步不变。损坏载荷返回 ErrBadSnapshot 且现有状态不变。
12. 所有时间只来自 SetTick，SetTick 只允许前进；过期判定以到达或超过到期步为准。

硬约束：并发批准与完成按同一临界区结算且只产生一个授予（并发/原子）；同一受托人重复批准不重复计数（幂等/顺序）；受托人数量、案件数量与案件窗口都有上限（上限/预算）；快照整体恢复且未结案件不复活已结状态（快照/恢复）。

交付时给出同一受托人重复批准前后的计数、撤销受托人后案件的批准集合与完成结论，以及并发完成时唯一授予的编号。

## 运行方式

```bash
go test ./...
```
