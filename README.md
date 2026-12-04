# batch58-go-game-dev-14

模块路径：`gsb/batch58-go-game-dev-14`
包名：`task`
实现文件：`skill_charge_ledger.go`
用例目录：`tests/`

## 题面


玩家连续两帧消耗同一技能，第二次消耗后充能计时从头开始，原本该在第十帧补回的一层被推迟；同帧两个操作同时提交，服务端一边扣了两层充能，一边两边都提示冷却中；被控制锁定的技能在提交失败后，另一个本来可用的技能也被全局冷却挡住。排查发现充能计时在每次消耗时都被重置，全局冷却在失败分支也会被打开，且同一操作标识的重复提交没有留下可复查的回执。请在模块 `gsb/batch58-go-game-dev-14` 的文件 `skill_charge_ledger.go` 中实现包名 `task`、核心类型 `SkillChargeLedger` 的技能充能账本：以帧为唯一时钟，多充能按到期帧逐层补回，全局冷却只由成功消耗开启。

公开接口：
NewSkillChargeLedger(cfg ChargeConfig) *SkillChargeLedger
Config() ChargeConfig
Frame() int64
AdvanceTo(frame int64) (AdvanceReport, error)
RegisterSkill(spec SkillSpec) error
SkillCount() int
Lookup(skillID string) (SkillState, bool)
Charges(skillID string) (int, error)
Ready(skillID string) (bool, error)
NextChargeFrame(skillID string) (int64, error)
Consume(skillID, actionID string) (ConsumeResult, error)
LockUntil(skillID string, frame int64) error
GlobalReady() bool
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 技能标识为空、充能数小于一或超过配置的每技能上限、充能间隔小于配置下限，注册返回 ErrInvalidSkill；配置本身非法返回 ErrInvalidConfig；重复注册返回 ErrSkillExists。
2. 注册成功时充能为满层，下次充能帧为零；所有技能状态只能在注册后查询，未知技能返回 ErrSkillNotFound。
3. 帧只能前进：推进到当前帧是空操作，推进到更小帧返回 ErrFrameRegression 且不改变任何技能。
4. 从满层消耗一层后，下次充能帧等于当前帧加该技能的充能间隔；已低于满层时再次消耗只减少当前层数，不重置正在进行的充能进度。
5. 推进到某个到期帧时，该技能补回一层；仍未满层则下次充能帧累加一个间隔，补满后下次充能帧归零。
6. 一次推进跨过多个到期帧时，按顺序逐层补回，未满层继续顺延，补满即停止并清零计时，不得只补一层。
7. 消耗按固定顺序判定：未知技能、空操作标识、重复操作标识、锁定、全局冷却、无充能；任一步拒绝都不得扣除充能或开启全局冷却。
8. 同一操作标识的重复提交返回首次回执并标记为重复，帧号、剩余层数与下次充能帧与首次一致，不再扣除充能；同一标识换到另一技能提交返回 ErrInvalidAction。
9. 锁定截止帧早于当前帧或早于已有锁定截止帧返回 ErrFrameRegression；锁定到期帧等于当前帧时当帧即可消耗；锁定期间充能照常补回。
10. 成功消耗后开启全局冷却，截止帧等于当前帧加配置的全局冷却帧数；冷却期内任何技能消耗返回 ErrGlobalCooldown，零帧冷却表示不限制。
11. 就绪判定要求至少一层充能、当前帧不早于锁定截止帧、且全局冷却已结束；三者缺一即返回 false。
12. 快照覆盖当前帧、全部技能的最大层数、当前层数、充能间隔、下次充能帧、锁定截止帧、全局冷却截止帧与操作回执；恢复是整体替换，损坏或空载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：消耗、扣层与全局冷却开启在同一步完成，同一技能并发消耗不得突破层数（并发/原子）；充能层数、单次补回与锁定截止帧都有明确上限，帧只能前进（上限/预算、确定性/帧序）；操作标识跨帧重复提交按首次回执幂等返回（幂等/顺序）；快照按帧号与绝对计时整体恢复（快照/恢复）。交付时给出连续消耗后的充能到期帧、并发消耗的胜负，以及一次推进跨多个到期帧后的层数与计时。


## 运行方式

```bash
go test ./...
```
