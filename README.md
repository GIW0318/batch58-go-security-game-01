# batch58-go-game-dev-17

模块路径：`gsb/batch58-go-game-dev-17`
包名：`task`
实现文件：`draft_pick_arbiter.go`
用例目录：`tests/`

## 题面

对局的禁用与选用阶段出现异常：同一名角色在同一场里被两边各选一次，双方阵容出现重复角色；某个回合到达时限后没有任何选择，整场停在该回合；同一操作标识因网络重复提交被执行两次，轮次前进了两格。需要在模块 `gsb/batch58-go-game-dev-17` 的文件 `draft_pick_arbiter.go` 中实现包名 `task`、核心类型 `DraftPickArbiter` 的禁用选用裁决器：装载候选池、按计划开始、提交选择、到达时限后自动补选，并维护双方阵容。

公开接口：
NewDraftPickArbiter(cfg DraftConfig) *DraftPickArbiter
Config() DraftConfig
SetNow(now time.Time)
LoadPool(entries []PoolEntry) error
StartDraft(plan []DraftTurn) error
Submit(action DraftAction) (DraftProgress, error)
AutoAdvance(now time.Time) (DraftProgress, error)
CurrentTurn() (TurnView, bool)
Roster(teamID string) ([]string, error)
Status() string
AvailableCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 候选池只能在开始前装载；条目为空返回 `ErrInvalidEntry`，重复返回 `ErrPoolDuplicate`，超过上限返回 `ErrPoolBudget`，失败时保持原池不变；重复装载或开始后装载都返回 `ErrDraftStarted`。
2. 开始要求候选池已装载、计划非空、计划中恰好出现两个不同队伍、每个回合的队伍与类型合法；每队选用数量必须等于配置值，每队禁用数量不得超过配置值；计划不合法返回 `ErrInvalidPlan`。
3. 计划总回合数超过候选池条目数时拒绝开始并返回 `ErrInvalidPlan`；开始成功后状态为 active，当前回合为计划第一项，截止时刻等于当前时刻加每回合时限。
4. 提交按顺序判定：已完成返回 `ErrDraftCompleted`；未开始返回 `ErrDraftNotStarted`；操作标识重复返回 `ErrActionExists`；到达或超过当前回合截止时刻返回 `ErrTurnExpired`；队伍不符返回 `ErrWrongTeam`；类型不符返回 `ErrWrongKind`；条目不在池中或已被使用返回 `ErrEntryUnavailable`。
5. 操作标识的去重先于其他业务判定，同一标识无论队伍、类型、条目是否相同都只允许一次，重复提交不消耗回合也不改变状态。
6. 选用成功把条目写入该队阵容并推进回合；禁用成功只消耗条目，不进入任何阵容；两种操作都会让该条目从可选用集合移除，同一角色不能再次被选用或禁用。
7. 每推进一个回合，下一回合截止时刻等于当前时刻加每回合时限；最后一个回合完成后状态为 completed，当前回合为空。
8. 自动补选只在 active 且到达或超过截止时刻时执行，未到时限返回 `ErrNotDue`；补选选择当前可用条目中标识字典序最小的一项，按当前回合的队伍与类型记账，并增加自动补选计数。
9. 每次自动补选只推进一个回合，即使下一回合的截止时刻也已经过去，也必须由下一次调用继续推进，不得一次跨过多个回合。
10. 计划中每队禁用数量允许少于配置上限；只要求不超过上限，不要求每队用满。每队选用数量必须恰好等于配置值。
11. 阵容查询只接受计划中出现过的队伍，返回该队按选用顺序排列的条目副本；未知队伍返回 `ErrUnknownTeam`；可用条目数随禁用与选用同步减少。
12. 快照覆盖候选池、已用条目、计划、当前回合、双方阵容、截止时刻、自动补选计数与已用操作标识；恢复后从当前回合继续，损坏载荷返回 `ErrBadSnapshot` 且现有内容不变。

硬约束：提交、条目占用与回合推进同一步完成（并发/原子）；操作标识一次性、回合单向推进（幂等/顺序）；候选池与每队禁用数量有上限（上限/预算）；快照恢复保留当前回合与已用条目（快照/恢复）。交付时给出重复操作标识、到达时限后的自动补选与候选池不足三组输入下的状态与阵容。

## 运行方式

```bash
go test ./...
```
