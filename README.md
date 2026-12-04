# batch58-go-game-dev-02

模块路径：`gsb/batch58-go-game-dev-02`
包名：`task`
实现文件：`threat_table_arbiter.go`
用例目录：`tests/`

## 题面

副本首领的目标在两名玩家之间来回跳动：第二名玩家的仇恨只比当前目标高一点，目标就立刻换人，近战玩家因此反复丢失背身输出窗口；嘲讽结束后目标又直接跳到最高仇恨者，没有留出稳定的切换节奏。团队只能看到最终目标，无法解释某次切换是因为阈值、嘲讽还是目标离场。范围是 gsb/batch58-go-game-dev-02 的 threat_table_arbiter.go，核心类型为 ThreatTableArbiter，负责参与者加入离场、仇恨累计、个人上限、按比例削减、仇恨转移、限时嘲讽与目标选择。构造用 NewThreatTableArbiter(cfg ThreatConfig)，主要接口包括 JoinEncounter(actorID string) error、LeaveEncounter(actorID string) error、AddThreat(actorID string, amount int64) error、DropThreat(actorID string, percent int) error、TransferThreat(fromID, toID string, amount int64) error、Taunt(actorID string, duration time.Duration) error、CurrentTarget() string、ThreatOf(actorID string) (int64, bool)、Table() []ThreatEntry、Reset() int、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 参与者标识不能为空且不能重复；人数达到 MaxActors 后 JoinEncounter 返回 ErrActorLimit。每名参与者获得只增的加入序号，初始仇恨为零。
2. 离场只接受在场参与者；当前目标离场后立即从剩余参与者中取最高仇恨者，不套用 110% 迟滞；没有正仇恨时目标为空。
3. AddThreat 只接受在场参与者与正数；个人仇恨上限为 MaxThreatPerActor，超过上限的部分直接丢弃，后续减仇恨不会把丢弃部分补回。仇恨值为整数，所有累计和扣减都不产生小数。
4. 目标为空时，第一次正值仇恨立即成为目标；同仇恨按加入序号早者优先，保证同一输入得到同一结果。
5. 当前目标存在时，挑战者仇恨乘以 100 大于等于当前目标仇恨乘 SwitchPercent 才切换；正好达到阈值切换，低于阈值保持不变。比较使用整数运算，避免浮点误差让边界抖动。
6. Taunt 只接受在场参与者与正时长；同一时刻只允许一个嘲讽，重复嘲讽返回 ErrTauntActive；嘲讽期间目标强制为嘲讽者，仇恨变化不改变目标。
7. 嘲讽到达到期时刻的同一时刻即失效；失效后按 SwitchPercent 从嘲讽者重新比较，不直接跳到最高仇恨者。
8. DropThreat 接受 0 到 100 的整数百分比，按向下取整扣减，最低为零；非法百分比返回 ErrInvalidPercent。减仇恨后按同一迟滞规则重选目标。
9. TransferThreat 要求来源与目标都在场且不同、数量为正、来源仇恨足够；不足返回 ErrInsufficientThreat，来源等于目标返回 ErrSameActor。转移原子完成，目标超过个人上限的部分丢弃。
10. Table 按仇恨降序、加入序号升序返回完整副本，并标记当前嘲讽者；Reset 清空参与者、目标与加入序号并返回被清除人数。输出副本不得暴露内部可变状态，调用方修改返回值不影响后续判定。
11. 快照保存仇恨、加入序号、活动目标与嘲讽绝对到期时刻；恢复时校验序号唯一、仇恨非负且不超上限，坏快照返回 ErrBadSnapshot 且原表不变。所有操作在同一把锁内完成，同一输入与同一模块时钟下结果完全可重复。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死；所有目标选择只依赖内存中的仇恨表与模块时钟。交回 100% 与 110% 两个边界的换目标记录、嘲讽到期前后的目标序列以及快照恢复后的仇恨排序。

## 运行方式

```bash
go test ./...
```
