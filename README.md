# batch58-go-game-dev-20

模块路径：`gsb/batch58-go-game-dev-20`
包名：`task`
实现文件：`gathering_node_board.go`
用例目录：`tests/`

## 题面

采集区里两名玩家同时点同一个矿点，两人都显示认领成功，产出被结算了两次；另一个矿点在玩家认领后迟迟没有采集，过了认领期限仍显示占用，其他玩家无法接手。还有一次维护后，矿点的刷新时刻从认领时刻重新起算，实际采集更晚的节点反而先刷新。范围是模块 `gsb/batch58-go-game-dev-20` 的文件 `gathering_node_board.go`，包名 `task`，核心类型 `GatheringNodeBoard`，负责节点登记、认领、释放、采集、逻辑帧推进、收益预算和快照恢复。

公开接口：
NewGatheringNodeBoard(cfg BoardConfig) *GatheringNodeBoard
Config() BoardConfig
RegisterNode(def NodeDef) error
Tick() uint64
AdvanceTo(tick uint64) ([]NodeEvent, error)
Claim(nodeID, playerID string) (Claim, error)
Release(nodeID, playerID string) error
Harvest(nodeID, playerID string) (HarvestResult, error)
Node(nodeID string) (NodeState, bool)
PendingClaims(playerID string) int
PlayerYield(playerID string) (int, int)
ResetBudget(playerID string) error
Events() []NodeEvent
ClearEvents()
NodeCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 节点登记要求节点标识非空、单次产出大于零、认领时长与刷新时长都大于零；违反返回 ErrInvalidNode；重复返回 ErrNodeExists；节点总数达到上限返回 ErrNodeLimit。
2. 认领只接受就绪节点；未知节点返回 ErrUnknownNode，已占用或枯竭返回 ErrNodeBusy；玩家标识为空返回 ErrInvalidPlayer；成功后记录认领人与到期帧，到期帧等于当前帧加认领时长。
3. 每个玩家的待处理认领数达到上限时，新认领返回 ErrClaimLimit 且不改变节点；已到期、已采集或已释放的认领不占名额。
4. 释放只由认领人发起：未知节点返回 ErrUnknownNode，未认领返回 ErrNodeNotClaimed，非认领人返回 ErrNotClaimant；成功后节点立即回到就绪并清空认领信息。
5. 采集只由认领人发起：未认领返回 ErrNodeNotClaimed，非认领人返回 ErrNotClaimant；玩家剩余收益预算小于节点单次产出返回 ErrYieldBudget，节点与认领保持不变。
6. 采集成功后按节点单次产出计入玩家已用收益，节点转为枯竭并记录刷新帧；刷新帧以实际采集帧为锚点，等于采集帧加刷新时长，与认领帧无关；认领名额同时释放。
7. 每推进一帧，先结算到期的认领并回到就绪，再结算到达刷新帧的枯竭节点；同一帧多个节点按节点标识稳定处理，事件顺序不随登记顺序变化。
8. 推进目标小于当前帧返回 ErrTickRegression 且状态不变；等于当前帧不推进也不产出事件；必须逐帧结算，不能跳帧。
9. 事件包含帧号、节点、类型与玩家；类型覆盖认领、释放、采集、认领到期和刷新；事件读取返回副本，清空后为零；日志达到上限后丢弃最早事件。
10. 节点查询返回状态副本，包含认领人、认领帧、到期帧、枯竭帧与刷新帧；未知节点返回 false；待处理认领数只统计当前被该玩家占用的节点。
11. 收益查询返回已用与剩余预算；重置预算只把已用清零，不清空任何认领、不改变节点归属，也不影响其他玩家；玩家标识为空返回 ErrInvalidPlayer。
12. 认领、释放、采集、预算更新与事件追加必须在同一临界区完成；并发认领同一就绪节点只能有一个成功，其余为 ErrNodeBusy，不允许同一节点出现两个认领人。快照包含当前帧、节点状态、收益与事件；恢复后到期帧与刷新帧保持绝对帧号；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：并发认领单胜者（并发/原子）；认领到期与刷新按逻辑帧唯一致（确定性/帧序）；节点数、每人待处理认领与收益预算有上限（上限/预算）；快照按绝对帧号整体恢复（快照/恢复）。

交付时给出并发认领的胜负、认领到期与刷新在指定帧的节点状态，以及恢复后继续推进的刷新事件；所有随包检查通过，不得按固定输入写死结论。

## 运行方式

```bash
go test ./...
```
