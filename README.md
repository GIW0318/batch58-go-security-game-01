# batch58-go-game-dev-18

模块路径：`gsb/batch58-go-game-dev-18`
包名：`task`
实现文件：`ability_charge_arbiter.go`
用例目录：`tests/`

## 题面

战斗回放里同一名玩家在同一逻辑帧连点两次技能，结算把充能恢复时刻整体推后：第一次施放已让技能进入恢复，第二次施放又把计时器从头开始，下一格充能晚了好几帧。另一个异常是技能只剩一格充能时，同一帧的三个施放意图有两个被判成功，充能扣成负数；服务重启后正在恢复的技能直接回满。范围是模块 `gsb/batch58-go-game-dev-18` 的文件 `ability_charge_arbiter.go`，包名 `task`，核心类型 `AbilityChargeArbiter`，负责技能登记、帧推进、施放裁决和快照恢复。

公开接口：
NewAbilityChargeArbiter(cfg ArbiterConfig) *AbilityChargeArbiter
Config() ArbiterConfig
Register(def AbilityDef) error
SetRate(playerID string, rate uint64) error
AdvanceTo(tick uint64) ([]RechargeEvent, error)
CastBatch(frame uint64, intents []CastIntent) ([]CastResult, error)
Charges(playerID, abilityID string) (ChargeState, bool)
Tick() uint64
AbilityCount() int
Events() []RechargeEvent
ClearEvents()
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记要求玩家与技能标识非空；最大充能在一到配置上限之间；单格恢复帧数大于零；初始充能在零到最大充能之间。违反任一条件返回 ErrInvalidDefinition；同一玩家同一技能重复返回 ErrAbilityExists；登记总数达到上限返回 ErrAbilityLimit。
2. 新登记技能按初始充能呈现；查询未知技能返回 false；每个玩家恢复速率默认一，可由 SetRate 调整，速率为零、超过上限或玩家空白返回 ErrBadRate；调整从当前帧起影响后续推进，不追溯已结算帧。
3. 推进目标不得小于当前帧；小于返回 ErrTickRegression 且状态不变；等于当前帧不推进也不产出事件；必须逐帧结算，不能跳帧。
4. 每技能只有一条恢复计时器：充能未满且未计时时，施放后从单格恢复帧数起算；已在恢复中再次施放不重置、不延长，也不启动第二条计时器。
5. 每推进一帧，恢复中的技能按玩家当前速率扣减剩余帧数；归零恢复一格；未满则下一格重新计满；速率超出的部分结转到下一格；充能已满后多出的进度直接丢弃，不跨上限累计。
6. 每次恢复出充能追加一条事件，含帧号、玩家、技能和恢复后充能；同帧多个技能的事件按玩家标识、技能标识稳定排序。
7. 施放接收帧号与一组意图；帧号小于上次接收帧返回 ErrStaleFrame 且整批不生效；同批意图序号必须唯一，重复返回 ErrDuplicateOrder 且整批不生效；通过后按序号裁决。
8. 未知技能返回未接受结果，不改变状态；充能为零返回未接受结果（无充能）；有充能则扣一格并返回接受结果和剩余充能。
9. 同批内后续意图按当时充能判定；不允许按批首快照预先统一扣减，也不允许失败意图回滚已成功的意图。
10. 裁决、扣减和计时器启动必须在同一临界区完成；只剩一格时并发施放只能有一个被接受，其余无充能，充能不为负。
11. 查询返回副本，含充能、最大充能、单格帧数、剩余帧数、恢复中标记和当前速率；修改返回值不影响台账；事件读取返回副本，清空后为零。
12. 快照含当前帧、上次接收帧、各技能充能与恢复进度、速率和事件；恢复后继续推进的结果必须与未中断一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变；恢复是整体替换。

硬约束：逻辑帧与施放序号决定唯一结算顺序（确定性/帧序）；扣减与计时器启动原子完成（并发/原子）；技能数、充能格数、速率和事件日志有上限（上限/预算）；快照按绝对帧号整体恢复（快照/恢复）。

交付同帧两次施放后的充能变化、速率大于剩余帧数的推进结果，以及恢复后继续推进的帧号对照；所有随包检查通过，不得按固定输入写死结论。

## 运行方式

```bash
go test ./...
```
