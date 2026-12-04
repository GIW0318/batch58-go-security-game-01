# batch58-go-game-dev-08

模块路径：`gsb/batch58-go-game-dev-08`
包名：`task`
实现文件：`control_decay_arbiter.go`
用例目录：`tests/`

## 题面

一场持续控制链里，同一目标在第三次眩晕时只停了不到一帧，第四次却仍被判定为可用；换一个控制类别后，递减阶段又被从头计算，治疗与减速的免疫窗口互相覆盖。排查还看到，免疫结论反复刷新归零计时，导致目标在很长一段时间里既不吃控制也不恢复首档。范围是 gsb/batch58-go-game-dev-08 的 control_decay_arbiter.go，包名 task，核心类型 ControlDecayArbiter，负责目标登记、控制申请、阶段递减、生效效果、到期清扫与快照恢复。

公开接口：NewControlDecayArbiter(cfg DiminishConfig) *ControlDecayArbiter；Config() DiminishConfig；RegisterTarget(targetID string) error；ApplyControl(targetID, category string, baseTicks uint64) (ControlResult, error)；Advance(tick uint64) error；ActiveEffect(targetID, category string) (ActiveControl, bool)；StageOf(targetID, category string) (int, bool)；ExpireEffects() int；ResetTarget(targetID string) bool；TargetCount() int；ImmuneCount(targetID string) int；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 目标标识去空格后必须非空；重复登记返回 ErrTargetExists；活动目标数量受 MaxTargets 限制，达到上限返回 ErrTargetLimit，不得驱逐已登记目标。
2. 控制类别只接受 stun、root、silence；空类别返回 ErrInvalidRequest，其他类别返回 ErrUnknownCategory；基础时长必须为正，否则 ErrInvalidRequest。
3. 每个目标按类别独立维护阶段；StagePercents 决定各阶段百分比，空阶梯或负百分比返回 ErrInvalidRequest；阶段从零开始，每次申请后前进一档，最后一档保持不再前进。
4. 有效时长等于基础时长乘当前阶段百分比再向下取整；结果为零即免疫，返回 Immune 为 true、阶段仍按规则前进，且不生成生效效果。
5. 生效效果从当前帧起算，结束帧等于当前帧加有效时长；同类控制再次生效时替换旧效果，不同步叠加剩余时长；stun、root、silence 三个类别互不影响。
6. 当前帧达到结束帧时效果不再生效，但记录保留到清扫；ExpireEffects 只清除已到结束帧的效果并返回条数，重复清扫返回零。
7. 距离该目标该类别上一次实际生效的申请达到 ResetWindowTicks 后，下一次申请把阶段归零再计算；免疫结论不刷新这个归零计时。
8. 免疫结论不清除同类已经生效的效果，也不改变其他类别的阶段；免疫次数按目标与类别累计，供 ImmuneCount 汇总。
9. 同一目标同一类别的阶段读取、阶段前进与效果替换必须原子完成：两个并发申请只能分别拿到相邻的两个阶段，不得出现相同阶段的两个成功结果。
10. Advance 只接受严格递增的帧号，相等或更小返回 ErrTickRegression；被拒绝的帧号不得改变当前帧，也不得触发效果到期。
11. ResetTarget 清空该目标的阶段、归零计时、免疫计数与生效效果，但目标仍保持登记；没有可清状态时返回 false；未知目标返回 false。
12. 快照覆盖当前帧、全部目标的阶段、归零计时、免疫计数与生效效果；恢复后阶段、效果起止帧与计数保持，帧号不得回退；恢复空载荷或损坏结构返回 ErrBadSnapshot 且现有状态不变。

硬约束：阶段前进与效果替换必须原子完成（并发/原子）；目标数量、阶段档位与效果时长共同构成上限（上限/预算）；快照恢复保留帧号与阶段（快照/恢复、幂等/顺序）。交付时给出同一类别连续四次申请的有效时长与免疫结论，以及跨类别申请后的阶段对照。

## 运行方式

```bash
go test ./...
```
