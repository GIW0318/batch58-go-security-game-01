# batch58-go-safety-other-01

模块路径：`gsb/batch58-go-safety-other-01`
包名：`task`
实现文件：`privacy_impact_registry.go`
用例目录：`tests/`

## 题面

活动从第一版升到第二版后，第一版的批准结论仍被读取方当成当前有效；批准条件已经到期，状态仍显示已批准，读取方的权限也没有收回；同一版本已有一份在途评估，第二份又被接受并各自产生了裁决。需要在模块 `gsb/batch58-go-safety-other-01` 的文件 `privacy_impact_registry.go` 中实现包名 `task`、核心类型 `PrivacyImpactRegistry` 的隐私影响评估与审计登记库：活动版本只增不减，评估只对提交时的当前版本有效，条件按绝对到期时刻失效，版本推进要把旧结论封存为已替代。

公开接口：
NewPrivacyImpactRegistry(cfg PrivacyConfig) *PrivacyImpactRegistry
Config() PrivacyConfig
SetNow(now time.Time)
RegisterActivity(activity ProcessingActivity) error
Submit(req AssessmentRequest) (PrivacyAssessment, error)
Decide(req DecisionRequest) (PrivacyAssessment, error)
Status(activityID string) (ActivityStatus, bool)
Assessment(assessmentID string) (PrivacyAssessment, bool)
ReassessDue() []string
ExpireConditions() int
ActivityCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 活动编号非空、版本从 1 开始、风险级别只接受 low、medium、high、数据类别至少一项；不合法返回 ErrInvalidActivity。
2. 同一活动同一版本重复登记返回 ErrActivityExists；新版本必须严格大于当前版本，否则返回 ErrStaleActivityVersion；版本推进要把该活动所有已提交、已批准、已过期的评估置为已替代，并记录替代来源为活动编号与版本号的组合；封存记录仍保留原裁决人、结果与条件，查询可见但不能再次裁决。
3. 评估提交要求活动存在、评估编号与评估人都非空、提交版本等于活动当前版本；未知活动返回 ErrActivityNotFound，版本不符返回 ErrVersionMismatch，空字段返回 ErrInvalidAssessment。
4. 同一活动同一版本只允许一份在途评估；已存在 submitted 或 approved 的评估时，新提交返回 ErrActiveAssessment；评估编号全局唯一，重复返回 ErrAssessmentExists。
5. 只有 submitted 状态的评估可以裁决；未知评估返回 ErrAssessmentNotFound；已替代返回 ErrAssessmentSuperseded；已批准、已驳回或已过期返回 ErrAlreadyDecided。
6. 裁决人与结果必须有效，结果只接受 approved 与 rejected；不合法返回 ErrInvalidDecision；rejected 不允许携带条件。
7. 高风险活动的批准至少需要一条条件，否则返回 ErrConditionsRequired；条件编号非空且在同一评估内唯一，到期时刻必须晚于当前时刻，否则返回 ErrInvalidDecision；条件条数超过上限返回 ErrConditionBudget，整单拒绝而不是截断。
8. low 与 medium 活动可以不附带条件直接批准；批准后评估状态为 approved，记录裁决人、结果、裁决时刻与条件副本。
9. 活动状态：没有评估为 unassessed，有在途评估为 under_assessment，有效批准为 approved，被驳回或已替代为 reassessment_required，条件到期为 expired。
10. 活动状态查询要把最早到期的条件作为有效截止时刻；没有条件时截止时刻为零值；任一条件在到达到期时刻即视为到期，不需要等待清扫。
11. ExpireConditions 把条件已到期的批准评估置为 expired 并返回变更条数，重复调用返回 0；条件到期后在同一版本重新提交评估时，新评估从当前时刻重新计算，旧到期时刻不参与；ReassessDue 返回所有 unassessed、reassessment_required 与 expired 的活动编号，按字典序排序。
12. 快照保留活动版本、评估状态、裁决人、条件与绝对到期时刻；恢复后已过期批准不得复活；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：活动版本只增不减，评估只对提交时的当前版本有效，裁决只能发生一次且终态不可改写（幂等/顺序）；同一评估的并发裁决只有一个成功，版本推进与旧结论封存在同一步完成（并发/原子）；单次批准的条件条数有固定上限，超限整单拒绝（上限/预算）；快照保留绝对到期时刻，恢复后已过期批准不得复活（快照/恢复）。

最后给出活动版本推进后的旧结论状态与待重评清单、条件到期前后的有效状态，以及同一评估并发裁决的终态。

## 运行方式

```bash
go test ./...
```
