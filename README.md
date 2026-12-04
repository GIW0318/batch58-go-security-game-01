# batch58-go-game-dev-11

模块路径：`gsb/batch58-go-game-dev-11`
包名：`task`
实现文件：`rollback_input_arbiter.go`
用例目录：`tests/`

## 题面

同一帧的输入在两台机器上得到不同结果：迟到输入到达后，模拟帧没有从最早受影响的一帧重新推进，而是直接把新动作记到当前帧，后续帧与对端持续不一致。范围是 gsb/batch58-go-game-dev-11 的 rollback_input_arbiter.go，包名 task，核心类型 RollbackInputArbiter，负责参战玩家、逐帧逐玩家输入、模拟水位、确认水位与回滚重演。

公开接口：NewRollbackInputArbiter(cfg RollbackConfig) *RollbackInputArbiter；Config() RollbackConfig；Join(player string) error；Players() []string；Submit(in FrameInput) (SubmitResult, error)；AdvanceTo(tick int) (AdvanceResult, error)；SimulatedTick() int；ConfirmedTick() int；PendingPlayers(tick int) []string；EffectiveInput(tick int, player string) (InputStatus, bool)；RollbackCount() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. Join 只允许在模拟水位为 0 时加入；空名返回 ErrInvalidPlayer，重复返回 ErrPlayerExists，超过 MaxPlayers 返回 ErrPlayerLimit；Players 按字典序返回。
2. 提交帧号必须为正、序号必须为正，否则返回 ErrInvalidFrame；玩家未加入返回 ErrUnknownPlayer；帧号不能超过当前模拟水位加 InputWindow，否则返回 ErrTickOutOfWindow。
3. 同一玩家同一帧只允许一个实数输入；完全相同的重复提交幂等成功；同一帧换动作或换序号返回 ErrInputConflict。
4. 缺失输入的帧按该玩家最近一次实数输入重复预测，没有历史时动作为 idle；EffectiveInput 对预测帧返回 Present=false、Predicted=true，对实数帧返回 Present=true、Predicted=false；预测只用于推进，不写入实数输入集合。
5. AdvanceTo 只能向前推进；目标不大于当前模拟水位返回 ErrBackwardAdvance；一次推进超过 MaxAdvanceFrames 返回 ErrAdvanceBudget 且不改变水位；返回的 PredictedTicks 列出所有至少有一名玩家使用预测的帧，升序且不重复。
6. ConfirmedTick 只统计从 1 开始连续、全部玩家都有实数输入的帧；预测帧不计入确认水位；PendingPlayers 返回该帧缺少实数输入的玩家，按字典序，且不包含未加入的玩家。
7. 对未确认但已模拟的帧补交实数输入时，只有它与该帧预测不同才触发回滚；回滚起点是该帧，RollbackCount 加一，从该帧到当前模拟水位的后续帧按新输入重新预测。
8. 补交输入与预测一致时只把该帧记为实数输入，不增加回滚计数；对已确认帧提交不同输入返回 ErrConfirmedConflict，相同输入幂等成功。
9. 回滚跨度按当前模拟水位减补交帧号加一计算，超过 MaxRollbackFrames 返回 ErrRollbackBudget，整次提交不得留下半条输入；超出输入窗口的提交不推进任何水位。
10. Snapshot 导出玩家、逐帧实数输入、模拟水位与回滚计数；Restore 整体替换，非法快照返回 ErrBadSnapshot 且保留原状态；恢复后已确认帧仍拒绝不同输入，回滚计数只增不减。
11. 所有提交和推进在临界区完成；同一帧并发提交不同动作只能有一个成功，其余返回 ErrInputConflict；同一帧并发提交完全相同的输入不得产生多条实数记录。

硬约束：确定性/帧序（预测与重演只依赖帧号和已收输入）；并发与原子（提交与推进互斥）；上限与预算（输入窗口、单次推进跨度和回滚跨度都有硬上限）；快照与恢复（确认水位与回滚计数整体保存）。

验收：交回可构建的模块与测试；全部用例通过；不得修改用例、跳过或按固定输入写死；并发提交与回滚重演自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
