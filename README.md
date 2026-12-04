# batch58-go-game-dev-09

模块路径：`gsb/batch58-go-game-dev-09`
包名：`task`
实现文件：`movement_budget_warden.go`
用例目录：`tests/`

## 题面

﻿对局服务端保存的权威位置与终端连续上报的位置开始对不上：同一帧被重复提交时角色向前跳了一段，跨越多帧的位移没有按帧累计判断就被接受，个别终端还能在没有许可的情况下直接跃迁到远处。回放同一段输入时，不同节点得到的位置也不一致。请实现模块 `gsb/batch58-go-game-dev-09` 中文件 `movement_budget_warden.go` 的包 `task`、核心类型 `MovementBudgetWarden`：服务端按帧号与位移距离裁决每次上报，只有预算内的位移才推进权威位置。

公开接口：
NewMovementBudgetWarden(cfg Config) *MovementBudgetWarden
Config() Config
SetTick(tick uint64) error
CurrentTick() uint64
JoinPlayer(playerID string, x, y float64, tick uint64) error
LeavePlayer(playerID string) error
GrantTeleport(playerID string, x, y float64) (TeleportGrant, error)
SubmitMove(in MoveInput) (MoveResult, error)
Position(playerID string) (Position, bool)
CorrectPoint(playerID string) (Position, bool)
Stats() WardenStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置包含参战人数上限、每帧位移预算、可累积帧数、最大帧间隔与瞬移凭据窗口；任一上限非正或数值不合法时，调用返回 ErrInvalidConfig，不得建立半成品状态。
2. JoinPlayer 要求玩家标识非空、坐标有限、人数未到上限且标识未登记；空标识返回 ErrInvalidPlayer，重复标识返回 ErrPlayerExists，超限返回 ErrPlayerLimit；加入时权威帧号等于传入帧号，剩余预算为零。
3. SetTick 只允许前进，回退返回 ErrTickOrder；瞬移凭据的到期步按当前逻辑步加窗口计算，等于到期步即视为过期。
4. SubmitMove 先校验玩家存在与坐标有限，未知玩家返回 ErrUnknownPlayer；提交帧号小于或等于该玩家权威帧号返回 ErrStaleTick，且位置、帧号与预算都不变化。
5. 帧差超过最大帧间隔返回 ErrTickGap；普通位移的可用额度等于剩余预算加上帧差乘每帧预算，累积总额有上限，超出上限的部分不再累积。
6. 位移距离超过可用额度返回 ErrOverBudget，同时给出沿原方向按可用额度截断的纠正点；被拒绝的上报不得推进权威位置或扣减预算。
7. 带瞬移标记的上报必须携带当前有效的凭据标识，缺失或标识不匹配返回 ErrTeleportRequired，过期返回 ErrTeleportExpired；落点偏离凭据目标返回 ErrTeleportTarget，且凭据不被消费。
8. 瞬移成功时消费凭据、把权威位置更新到目标点并清零剩余预算；普通移动成功时按实际距离扣减预算并推进帧号。
9. 同一玩家同一帧的并发上报只能有一个成功，其余必须得到 ErrStaleTick；成功与失败的分支共用同一临界区，不允许出现两个成功结果。
10. LeavePlayer 移除权威位置与未消费凭据，重复移除返回 ErrUnknownPlayer；腾出的名额可以被新玩家立即使用。
11. 快照覆盖配置、逻辑步、全部玩家位置与预算、未消费凭据和统计计数；恢复是整体替换，待消费凭据仍可继续使用，玩家的权威帧号与逻辑步都以快照为准。损坏载荷返回 ErrBadSnapshot 且现有状态不变。
12. 所有距离按二维欧氏距离计算，预算与纠正点使用同一套计算；相同输入序列必须得到相同的接受结果、剩余预算和纠正点。

硬约束：同一帧并发上报只能有一个成功（并发/原子）；累计预算有上限且拒绝不扣预算（上限/预算）；瞬移凭据一次性消费并按到期步拒绝（幂等/顺序）；快照整体恢复且帧号、预算、凭据按快照还原（快照/恢复）。

交付时给出同一帧两次上报的裁决与纠正点、一次过期凭据的拒绝结论，以及快照恢复前后同一玩家的位置与剩余预算。

## 运行方式

```bash
go test ./...
```
