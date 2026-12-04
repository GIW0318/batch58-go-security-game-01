# batch58-go-safety-auth-15

模块路径：`gsb/batch58-go-safety-auth-15`
包名：`task`
实现文件：`federation_trust_ledger.go`
用例目录：`tests/`

## 题面


三家机构完成联邦互认后，同一员工两次登录拿到不同信任锚，审计看到矛盾路径；上级更新声明后，旧代仍被用来建链，新代反被忽略；已退出联邦的签发者留下的标记，仍让下游放行。解析只取登记顺序最前的候选，不比较链长与锚优先级，也没有稳定次序；声明缺少代际水位，标记未与选中链绑定。请在模块 `gsb/batch58-go-safety-auth-15` 的文件 `federation_trust_ledger.go` 中实现包名 `task`、核心类型 `FederationTrustLedger` 的联邦信任账本：维护信任锚、上下级声明、信任标记与撤销墓碑，为叶子裁决唯一可信路径，按代际替换声明并按链上签发者校验标记。

公开接口：
NewFederationTrustLedger(cfg FederationConfig) *FederationTrustLedger
Config() FederationConfig
SetNow(now time.Time)
AddAnchor(spec AnchorSpec) error
AddStatement(spec StatementSpec) error
AddTrustMark(spec TrustMarkSpec) error
Resolve(subject, requiredMark string) (TrustChain, error)
RevokeEntity(entityID string) int
Status(entityID string) (EntityStatus, bool)
SweepExpired() int
StatementCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 实体标识为空、锚优先级为负、锚到期不晚于当前时刻，返回 ErrInvalidEntity；重复登记同一实体返回 ErrAnchorExists。
2. 声明签发者或主体为空、两者相同、代际小于一、到期不晚于当前时刻，返回 ErrInvalidStatement；声明不要求双方先单独登记。
3. 同一对上下级只留一条当前声明；新代际须严格大于已存代际，小于或等于返回 ErrStaleStatement；替换不占新名额，达到上限后新增另一对返回 ErrStatementBudget。
4. 标记签发者、主体、标记名须非空，到期须晚于当前时刻，否则返回 ErrInvalidMark；同一签发者、主体与标记名重复返回 ErrMarkExists；达到标记上限后新增返回 ErrMarkBudget。
5. 解析先校验主体：为空返回 ErrInvalidEntity，已撤销返回 ErrRevoked；本身是有效信任锚时返回叶子与锚相同、无链接且深度为零的链。
6. 非锚主体沿声明图反向查找，直到有效信任锚；声明过期、路径实体撤销、锚过期或撤销，使路径无效。
7. 无有效路径时按次序报错：仅因链长超过 MaxChainDepth 而失败的候选返回 ErrChainDepth；否则仅因声明过期而失败的候选返回 ErrExpiredStatement；其余返回 ErrNoTrustPath。
8. 多条有效路径比较：链长短者优先；链长相同则锚优先级小者优先；两者相同则按叶子到锚的实体序列字典序升序取第一条；结果与登记顺序无关。
9. 要求标记时，标记主体须是叶子、标记名一致、未过期、签发者未撤销且在链上，任一不满足返回 ErrMarkMissing；未要求时返回空标记列表。
10. RevokeEntity 留下撤销墓碑，返回涉及声明条数，签发者或主体命中都计入；重复撤销返回零；叶子撤销后解析返回 ErrRevoked，中间实体撤销后该路径无效。
11. SweepExpired 删除到期声明、信任锚与标记并返回总数，未到期条目与墓碑不受影响；Status 对已登记或仅剩墓碑的实体返回锚标志、撤销标志、声明数与标记数，未知实体返回 false。
12. 快照覆盖锚及优先级和绝对到期、声明代际和绝对到期、标记与撤销墓碑；恢复整体替换，已撤销实体不得复活，损坏或空载荷返回 ErrBadSnapshot 且原状态不变；时间判断只用 SetNow。

硬约束：同一对上下级的代际比较、替换与并发登记须原子完成，同一代际的并发提交只允许一个胜者（并发/原子）；路径按链长、锚优先级与实体序列裁决，登记顺序不影响结果（确定性/顺序）；链深、声明总数与标记总数各有上限，达到上限只拒绝新增而不驱逐（上限/预算）；快照按绝对到期与墓碑整体恢复，撤销结论不可逆（快照/恢复）。交付时给出同一叶子两条候选路径的取舍、旧代声明被拒的结论，以及撤销后快照恢复再解析的结果。

## 运行方式

```bash
go test ./...
```
