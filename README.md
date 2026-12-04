# batch58-go-game-dev-16

模块路径：`gsb/batch58-go-game-dev-16`
包名：`task`
实现文件：`target_lock_arbiter.go`
用例目录：`tests/`

## 题面

战斗目标锁定在多人对局里出现三类偏差：两名距离相同的敌人同时进入范围时，不同端锁到了不同目标；目标短暂离开视野后，每次刷新都重新计算宽限，锁定被无限延长；目标已经死亡，锁定仍保持到下一次主动切换。需要在模块 `gsb/batch58-go-game-dev-16` 的文件 `target_lock_arbiter.go` 中实现包名 `task`、核心类型 `TargetLockArbiter` 的目标锁定裁决器：按候选清单建立锁定、按 tick 刷新、在宽限内恢复或解除、切换目标与释放锁定。

公开接口：
NewTargetLockArbiter(cfg LockConfig) *TargetLockArbiter
Config() LockConfig
Acquire(playerID string, tick uint64, candidates []Candidate) (LockView, error)
Refresh(playerID string, tick uint64, candidates []Candidate) (LockView, error)
Switch(playerID, targetID string, tick uint64) (LockView, error)
Release(playerID string) error
InspectLock(playerID string) (LockView, bool)
ResetPlayer(playerID string) error
ActiveCount() int
PlayerCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 建立锁定要求玩家标识非空；候选数量超过配置上限返回 `ErrCandidateBudget`；候选实体标识重复返回 `ErrDuplicateCandidate`；已经处于锁定或宽限的玩家再次建立返回 `ErrAlreadyLocked`。
2. 可锁定条件是实体仍存活、当前可见、未隐匿、距离非负且不超过最大射程；在全部合格候选中先取距离最小，再取实体标识字典序最小，结果不受候选清单顺序影响。
3. 没有合格候选时返回 `ErrNoCandidate` 且不建立锁定；建立成功后状态为 held，记录锁定起始 tick 与本次候选快照。
4. 刷新要求玩家已有锁定，否则返回 `ErrNoLock`；刷新仍检查候选数量上限与重复标识。
5. 刷新时当前目标条件仍满足则保持 held 并清除宽限；目标不存在或暂时不满足条件时进入宽限，宽限截止 tick 等于首次失效 tick 加配置宽限，重复失效不得延长该截止 tick。
6. 宽限内目标重新满足条件则回到 held；到达或超过宽限截止 tick 仍未恢复则解除锁定并返回 `ErrLockLost`。
7. 目标死亡或进入隐匿是立即解除，不进入宽限；即使当时正处在宽限内，也立即解除并返回 `ErrLockLost`。
8. 切换只在 held 或宽限状态可用，目标必须出现在最近一次刷新的候选快照中且当前合格；切换到当前目标不改变状态、不消耗切换冷却。
9. 首次切换不受冷却限制；此后切换要求当前 tick 达到上次切换 tick 加配置冷却，否则返回 `ErrSwitchCooldown`；切换成功清除宽限并记录本次切换 tick。
10. 释放已有锁定会清除状态与候选快照，未锁定时返回 `ErrNoLock`；重置玩家是幂等的，没有锁定也返回成功；释放或重置会移除该玩家的记录，玩家计数随之减少；活动锁定数只统计 held 与宽限。
11. 同一玩家的建立、刷新、切换、释放在同一临界区内完成；同一 tick 与同一候选集合的重复计算得到相同目标。
12. 快照覆盖玩家锁定的目标、状态、宽限截止、上次切换 tick、切换是否发生过与候选快照；恢复后宽限与冷却按原 tick 继续判定，损坏载荷返回 `ErrBadSnapshot` 且现有内容不变。

硬约束：建立、刷新与切换的状态迁移原子（并发/原子）；宽限截止不因重复失效延长、切换冷却按 tick 单调（确定性/顺序）；候选数量与切换冷却有上限（上限/预算）；快照恢复保留宽限与冷却事实（快照/恢复）。交付时给出同距离并列、宽限内恢复、死亡与隐匿即时解除三组输入下的目标与状态。

## 运行方式

```bash
go test ./...
```
