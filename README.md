# batch58-go-game-dev-13

模块路径：`gsb/batch58-go-game-dev-13`
包名：`task`
实现文件：`magazine_cycle_guard.go`
用例目录：`tests/`

## 题面

武器供弹在 tick 推进后出现弹药总数对不上：换弹刚开始就从储备扣了弹、换弹中还能开火、同一 tick 连续开火超过额度，恢复状态后射击额度又被重置。玩家在训练场重复开火后，弹匣与储备的合计值也会随 tick 改变而漂移。范围是 gsb/batch58-go-game-dev-13 的 magazine_cycle_guard.go，包名 task，核心类型 MagazineCycleGuard，负责膛内与弹匣消耗、储备装填、选弹锁定、换弹推进、每 tick 射击额度与状态快照。错误统一用 ErrInvalidConfig、ErrInvalidAmmo、ErrInvalidShot、ErrReloading、ErrMagazineFull、ErrNoReserve、ErrNoAmmoType、ErrAmmoLocked、ErrEmpty、ErrFireBudget、ErrReserveLimit、ErrTickNotAdvanced、ErrBadSnapshot。

公开接口：NewMagazineCycleGuard(cfg MagazineConfig) (*MagazineCycleGuard, error)；Config() MagazineConfig；Tick() int64；Load(ammoType string, rounds int) error；SelectAmmo(ammoType string) error；Fire(shots int) (FireResult, error)；BeginReload() error；Advance(ticks int) error；State() WeaponState；Stats() MagazineStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 构造时弹匣上限、换弹 tick、每 tick 射击上限、单类型储备上限与总储备上限都必须为正，任一不满足返回 ErrInvalidConfig；全部推进使用逻辑 tick，不读真实时间。
2. 装填只接受非空弹药类型与正整数发数；单类型上限与总储备上限分别检查，两个上限同时接近时按更小可装量整次拒绝，不先填满单类型，也不留下部分写入。
3. 选弹类型只在膛内为零且弹匣为空时允许；换弹中选弹返回 ErrReloading，仍有弹时返回 ErrAmmoLocked，目标类型没有储备返回 ErrNoReserve。
4. 开火先消耗膛内那一发，再消耗弹匣；每次请求的发数超过本 tick 剩余额度时整次拒绝，不能先打一部分再报额度不足。
5. 同一 tick 内累计开火数受上限约束，tick 前进后额度清零；一次推进多个 tick 只结算至多一次换弹，不把多余 tick 用于下一次换弹。
6. 膛内与弹匣都空时开火返回 ErrEmpty；可用弹少于请求发数时打出全部剩余并标记空仓，不能只打请求数的一部分再报错。
7. 换弹要求弹匣未满、已选弹药类型、当前不在换弹且该类型储备大于零；否则分别返回 ErrMagazineFull、ErrNoAmmoType、ErrReloading 或 ErrNoReserve。
8. 换弹开始只登记剩余 tick，不从储备扣弹；换弹完成的那次 tick 才按弹匣缺口从储备扣减并填入，未完成时储备保持不变。
9. 换弹中开火、选弹、再次换弹都拒绝；空仓或被额度拒绝的开火不进入已射击计数，也不消耗本 tick 额度。
10. 逻辑 tick 只能严格前进，零或负数返回 ErrTickNotAdvanced；tick 前进会清零本 tick 已射击数，但不改变膛内、弹匣与储备。
11. 装填与开火、换弹、推进并发时按互斥原子结算：同一 tick 的成功开火总数不超过额度与可用弹，储备不会因并发装填超过上限。
12. 快照保存 tick、膛内、弹匣、弹药类型、换弹剩余、储备、本 tick 已射击数与累计计数；恢复后换弹剩余与射击额度继续有效，畸形快照拒绝且不改变现状态。

硬约束：并发与原子结算、每 tick 射击额度与储备上限、快照与恢复、tick 推进确定性。

验收：交回 magazine_cycle_guard.go 与配套行为测试，核对换弹完成才扣储备、并发开火不超过额度、空仓后额度不被吞掉；本地完整测试运行必须全部通过，不得改测试、跳过或按固定输入写死。

## 运行方式

```bash
go test ./...
```
