# batch58-go-game-dev-10

模块路径：`gsb/batch58-go-game-dev-10`
包名：`task`
实现文件：`replay_divergence_auditor.go`
用例目录：`tests/`

## 题面

联机对局的回放校验在第五帧之后失去同步，校验器却仍把后续帧记入已接受前缀；同一份录制重复校验得到不同结论，后到的正常帧覆盖了分叉位置，回退后旧的检查点也没有清理，最终连哪一帧最先出错都无法回答。录制端按帧号逐帧写入玩家指令与世界摘要，网络抖动会让指令乱序到达，偶发跳帧也会出现，校验器必须只相信从第一帧开始连续且摘要自洽的前缀，并且把首个不一致的帧固定下来。范围是 gsb/batch58-go-game-dev-10 的 replay_divergence_auditor.go，包名 task，核心类型 ReplayDivergenceAuditor，负责校验帧序、指令顺序、每帧指令预算与世界摘要链，在首个分叉处冻结状态，并允许回退到指定帧后重新接收。

公开接口：NewReplayDivergenceAuditor(cfg ReplayConfig) *ReplayDivergenceAuditor；Config() ReplayConfig；Append(frame ReplayFrame) error；Verify() (Divergence, bool)；Diverged() bool；Rewind(tick int) int；Frame(tick int) (ReplayFrame, bool)；LastTick() int；AcceptedTicks() int；CheckpointTicks() []int；Stats() ReplayStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. MaxTicks、MaxInputsPerTick、CheckpointEvery 任一不为正，或 GenesisDigest 为空时，Append 返回 ErrInvalidConfig，不接收任何帧。
2. 第一帧 Tick 必须为 1，其后每帧必须等于上一已接受帧加一；跳号、重号或倒序返回 ErrTickOrder，并记录 tick_gap 分叉。
3. 每帧指令数超过 MaxInputsPerTick 返回 ErrInputBudget，并记录 input_budget 分叉，该帧不进入前缀。
4. 指令按 PlayerID 严格升序，空 PlayerID、负 Sequence、重复玩家或乱序都返回 ErrInputOrder，并记录 input_order 分叉。
5. 每帧 PrevDigest 必须等于前一帧 StateDigest，第一帧必须等于 GenesisDigest；StateDigest 为空同样视为断链，返回 ErrDigestBreak，断链后不再比较后续帧内容。
6. 任一帧触发分叉后，后续 Append 一律返回 ErrDiverged，直到 Rewind 清除分叉；分叉期间不得覆盖已接受前缀。
7. Rewind(tick) 丢弃 tick 之后的所有帧并返回丢弃数量，同时删除大于 tick 的检查点；tick 为 0 表示清空全部帧，tick 超过当前帧数时不做改动，回退成功后 Diverged 立即为假。
8. 触发分叉的来帧不写入已接受前缀，分叉记录的 tick 是期望的下一个帧号，而不是来帧自报的帧号。
9. 每接受 CheckpointEvery 帧记录一个检查点，CheckpointTicks 升序返回；回退会删掉高位的检查点，重放只有再次到达该帧才补回，检查点用于定位重放起点而不改变帧内容。
10. 达到 MaxTicks 后新帧返回 ErrTickBudget，但不记录分叉，已接受前缀与检查点保持不变。
11. 快照包含配置、帧前缀、检查点与分叉；恢复后必须能继续校验，损坏字节或摘要链自相矛盾的快照返回 ErrBadSnapshot 且原状态不变。
12. 并发 Append 同一帧只允许一个成功，其余返回 ErrTickOrder 或 ErrDiverged，已接受前缀只保留一份，不重复写入。

硬约束：帧序与摘要链必须确定，同一输入序列在任何调用次序下得到同一分叉位置；快照与恢复要保留已接受前缀、检查点和分叉；帧数、每帧指令数都有预算上限，超限拒绝不能污染状态，预算拒绝与分叉冻结也不能混为一谈。

验收：交回首个分叉位置、回退后的已接受帧数、检查点变化和恢复后的续放结果；本地自测全部通过；不得修改校验规则或按固定帧号写死，只做本地实现。

## 运行方式

```bash
go test ./...
```
