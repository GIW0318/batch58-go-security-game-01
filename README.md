# batch58-go-safety-other-03

模块路径：`gsb/batch58-go-safety-other-03`
包名：`task`
实现文件：`taint_flow_ledger.go`
用例目录：`tests/`

## 题面

一份对外审计报表出现了不该出现的敏感字段：派生数据在生成时只带走了父对象的一部分标记，报表汇点在接收时也没有核对权限与完整集合；另一次，降密授权到期后仍能反复移除标记，撤销过的授权也继续生效。还有一回，两个流程同时从同一父对象派生同一个子对象，结果子对象出现两份不同的标记集合。需要把对象标记、派生并集、降密授权与汇点准入放在同一个本地账本里。

范围是 `gsb/batch58-go-safety-other-03` 的 `taint_flow_ledger.go`，包名 `task`，核心类型 `TaintFlowLedger`，负责标记传播、降密授权、撤销与汇点准入。公开接口：
NewTaintFlowLedger(cfg FlowConfig) *TaintFlowLedger
Config() FlowConfig
SetNow(now time.Time)
Register(obj ObjectInput) (ObjectRecord, error)
Derive(parentID, childID string, extra []string) (ObjectRecord, error)
Grant(grant DeclassGrant) (GrantRecord, error)
Declassify(objectID, grantID string) (ObjectRecord, error)
RevokeGrant(grantID string) error
TaintOf(objectID string) ([]string, bool)
Admit(objectID string, sink SinkSpec) (Admission, error)
SweepExpiredGrants() int
ObjectCount() int
GrantCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() FlowStats

需要落地的行为：
1. 注册对象时编号与来源必须非空，否则返回 ErrInvalidObject；标记必须属于配置的已知集合，否则返回 ErrMarkerUnknown；单个对象的标记数量超过上限返回 ErrMarkerLimit；编号重复返回 ErrObjectExists；对象总数超过上限返回 ErrObjectLimit。
2. 标记集合按去空白、转小写后比较，重复标记只保留一份；TaintOf 返回排序后的副本，未知对象返回 false。
3. Derive 要求父对象存在，否则返回 ErrObjectNotFound；子对象编号必须非空且尚未存在，已存在返回 ErrObjectExists；子对象标记等于父对象标记与附加标记的并集，并集仍受单对象标记上限约束。
4. 派生不修改父对象；对父对象降密不会回头清理已经生成的子对象标记，子对象保持生成时的集合。
5. Grant 要求授权编号、审批人、目标对象与标记集合完整，标记必须当前存在于目标对象上；到期时刻必须严格晚于当前时刻；违反任一项返回 ErrInvalidGrant；授权数量超过上限返回 ErrGrantLimit。
6. 授权只绑定一个目标对象与一组标记；在对象甲上签发的授权不能用于对象乙，对象不匹配按 ErrInvalidGrant 处理。
7. Declassify 要求对象与授权都存在；当前时刻到达或超过到期时刻返回 ErrGrantExpired，已撤销返回 ErrGrantRevoked；成功只移除该授权覆盖且仍存在的标记，重复应用同一授权幂等。
8. RevokeGrant 把已存在的授权置为已撤销；重复撤销返回 ErrGrantRevoked；未知授权返回 ErrGrantNotFound；撤销后该授权永久不能用于降密。
9. Admit 要求对象存在且汇点名称非空；对象当前标记是汇点允许集合的子集时返回允许结论并列出空阻塞集合；否则返回 ErrTaintBlocked，并在结论中按排序给出阻塞标记；准入不修改对象状态。
10. SweepExpiredGrants 删除到期授权并返回条数；未到期与已撤销授权保留；清扫后对已删除授权执行降密返回 ErrGrantNotFound。
11. 快照覆盖对象标记、来源、授权绑定、审批人、绝对到期时刻与撤销状态；恢复是整体替换，恢复后授权仍按绝对时刻判定，撤销状态保留；损坏载荷返回 ErrBadSnapshot 且状态不变。
12. 所有时间只来自 SetNow；同一对象同一时刻的重复查询结果一致，查询返回副本。

硬约束：注册、派生、签发与降密必须原子完成；并发派生同一子对象只能有一个成功；对象数、单对象标记数与授权数都有上限；快照按绝对时刻整体恢复。交付时给出父对象与子对象的标记并集、一次到期授权与一次撤销授权的降密结论，以及汇点阻塞标记的排序结果。

## 运行方式

```bash
go test ./...
```
