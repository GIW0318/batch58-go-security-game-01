# batch58-go-game-dev-03

模块路径：`gsb/batch58-go-game-dev-03`
包名：`task`
实现文件：`control_diminish_arbiter.go`
用例目录：`tests/`

## 题面

对局里同一个玩家连续吃到三次同类别控制，实际眩晕时长没有按预期递减，第四次仍然生效；另一个玩家的定身与沉默却共用了一套递减计数，两类控制互相放大。排查还发现，同一个技能结算被重复提交时推进了两次层数；免疫窗口过后，下一次控制只持续了很短时间。需要按目标与控制类别分别维护确定性的递减状态。

范围是 `gsb/batch58-go-game-dev-03` 的 `control_diminish_arbiter.go`，包名 `task`，核心类型 `ControlDiminishArbiter`，负责按逻辑帧推进递减状态、免疫窗口、重复结算识别与状态恢复。公开接口：
NewControlDiminishArbiter(cfg DiminishConfig) *ControlDiminishArbiter
Config() DiminishConfig
Tick() int64
AdvanceTick(tick int64) error
Apply(app ControlApplication) (ControlResult, error)
State(targetID, category string) (DiminishState, bool)
LookupApplication(applicationID string) (ControlResult, bool)
Reset(targetID, category string) error
ResetTarget(targetID string) int
SweepIdle() int
ActiveCount() int
CategoryCount(targetID string) int
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() DiminishStats

需要落地的行为：
1. Apply 要求结算编号、目标编号、控制类别非空且持续帧数为正，否则返回 ErrInvalidApplication；持续帧数按当前逻辑帧结算，AdvanceTick 只能严格前进，回退或原地不动返回 ErrTickOrder。
2. 某个目标与类别在重置窗口内第一次生效时，持续帧数完整保留，步数为零，结论为已施加。
3. 距上一次同类控制不超过窗口帧数时，每再来一次步数加一，有效时长按步数逐次减半并向下取整；未进入免疫时，有效时长最少保留一帧。
4. 步数达到配置的最大步数时本次控制进入免疫：有效时长零帧、免疫标记为真、结论为免疫；免疫持续帧数从本次结算时刻起算。
5. 免疫期内再次施加同类控制仍返回免疫，不延长免疫截止时刻，也不推进步数；免疫结束后第一次控制重新从完整时长开始，不继承旧步数。
6. 不同控制类别互不影响，不同目标互不影响；同一目标下每个类别单独计数，类别数量按目标统计。
7. 同一结算编号与相同载荷重复提交时幂等：返回当时的结论并把状态标为已重放，不改变步数、免疫截止时刻与统计中的新施加数量；编号相同但载荷不同返回 ErrApplicationConflict。
8. State 与 LookupApplication 返回副本，未知目标类别或未知结算编号返回 false；Reset 清除一个目标与类别，未知状态返回 ErrStateNotFound；ResetTarget 清除该目标全部类别并返回被清除的类别数。
9. 新增目标与类别使跟踪数量超过上限时返回 ErrTargetCapacity，已有状态不受影响；上限按目标与类别的组合计数。
10. SweepIdle 清除空闲超过配置帧数且不在免疫期的状态并返回条数；仍在免疫期或刚被结算过的状态保留。
11. 快照覆盖当前逻辑帧、每个目标与类别的步数、上次结算帧、免疫截止帧，以及已结算编号的原始结论；恢复是整体替换，恢复后帧序、步数与免疫截止时刻不变；损坏载荷返回 ErrBadSnapshot 且状态不变。
12. 所有推进与结算必须原子完成，同一逻辑帧内并发提交的多次控制按一次一个的次序推进步数，不能出现两次都拿到完整时长。

硬约束：结算与步数推进必须原子；同一帧内并发控制按顺序处理；免疫期内不延长截止时刻；跟踪数量与状态空闲期都有上限；快照按逻辑帧整体恢复。交付时给出三次连续控制的步数与有效帧数、免疫期内重复控制的截止帧对比，以及一次重复结算前后的统计差异。

## 运行方式

```bash
go test ./...
```
