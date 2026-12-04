# batch58-go-game-dev-06

模块路径：`gsb/batch58-go-game-dev-06`
包名：`task`
实现文件：`atb_turn_scheduler.go`
用例目录：`tests/`

## 题面

战斗回放里出现行动顺序错乱：同一速度的两个角色中，后加入的一方连续两次先手；加速效果生效后，该角色在下一帧仍按旧速度积累行动值；角色倒地后行动值继续增长，复活当帧立刻插入待行动序列。现有实现把行动值当成每次清零的计数器，导致快照恢复后顺序还会变化。需要把行动值积累、就绪排序与行动消耗收敛为确定性推进。范围是 gsb/batch58-go-game-dev-06 的 atb_turn_scheduler.go，包名 task，核心类型 AtbTurnScheduler，负责角色登记、逻辑帧推进、就绪排序、行动消耗与状态快照。

公开接口：
NewAtbTurnScheduler(cfg AtbConfig) (*AtbTurnScheduler, error)
Config() AtbConfig
Add(id string, speed int) error
Advance(ticks int) (int, error)
Ready() []Combatant
Next() (Combatant, bool)
Act(id string) (int, error)
Delay(id string, amount int) error
SetSpeed(id string, speed int) error
Down(id string) error
Revive(id string) error
Gauge(id string) (int, bool)
Stats() AtbStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求行动阈值大于零、行动值上限不低于阈值、单次推进上限大于零，否则返回 ErrInvalidConfig；角色标识必须非空、速度至少为 1，否则返回 ErrInvalidCombatant，标识重复返回 ErrDuplicateID；新角色行动值为 0 且处于存活状态。
2. Advance 先校验单次预算，负数或超过上限返回 ErrTicksBudget 并且不改变任何行动值；推进 n 帧等价于逐帧给每个存活角色增加一次当前速度，返回实际推进帧数。单次预算只约束本次调用，不跨多次调用累计。
3. 行动值不能为负；达到阈值即进入就绪集合，未达阈值只能等待下一次推进。
4. 就绪集合按行动值降序排列，行动值相同时按角色标识字典序升序；Next 返回第一位，无就绪角色返回 false；同一状态下重复查询顺序必须一致。
5. Act 只接受存活且就绪的角色，消耗恰好一个阈值并保留剩余行动值；未就绪或已倒地返回 ErrNotReady，未知标识返回 ErrUnknownID；成功行动计入行动次数统计。
6. Delay 从行动值中扣除给定数量，结果不低于 0；数量为负返回 ErrInvalidCombatant，未知标识返回 ErrUnknownID，已倒地返回 ErrNotReady。
7. SetSpeed 只影响之后推进帧的积累速度，不追溯已经累计的行动值；速度小于 1 返回 ErrInvalidCombatant。
8. Down 让角色退出就绪集合且不再积累行动值，重复调用不报错；Revive 让角色重新存活，重复调用不报错。
9. Act 的判定与扣减必须原子：同一就绪角色被并发调用时只有一个成功，其余得到 ErrNotReady，统计中的总行动次数只增加一次。
10. 角色倒地期间行动值保持冻结，复活后从冻结值继续；若冻结值已达到阈值，复活后可以立即进入就绪集合。
11. 行动值达到配置上限后继续推进不再增长，执行行动后保留下来的剩余值也不超过上限。
12. 快照包含配置、每个角色的速度与行动值、存活状态、行动次数以及总行动次数；恢复后就绪顺序、行动值与统计逐一一致；损坏载荷返回 ErrBadSnapshot 且现有状态保持不变。

硬约束：行动判定与扣减必须原子（并发/原子）；行动值上限与单次推进预算同时生效（上限/预算）；快照必须保留绝对行动值且不能把倒地角色变成存活（快照/恢复）；相同状态与相同推进序列必须给出相同就绪顺序（确定性/帧序）。

交付时说明同一角色两次并发行动的各自结论，以及快照恢复前后的就绪顺序；随包测试全部通过，不得修改测试、跳过或按固定输入写死；只做本地实现，仅依赖标准库。

## 运行方式

```bash
go test ./...
```
