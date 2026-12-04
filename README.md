# batch58-go-game-other-03

模块路径：`gsb/batch58-go-game-other-03`
包名：`task`
实现文件：`playtime_budget_meter.go`
用例目录：`tests/`

## 题面

同一台主机上的一个玩家连续玩了很久，系统在单次会话达到上限时只把计时停住，第二天仍显示昨天已经用掉的时长；暂停后继续游戏，暂停期间的心跳仍被计入；当天第一次越过提醒线时没有提示，之后每次心跳都重复提示；跨日时正在进行的会话既不结束也不结算，玩家可以带着昨天的会话继续消耗新一天的额度。请在模块 `gsb/batch58-go-game-other-03` 的文件 `playtime_budget_meter.go` 中实现包名 `task`、核心类型 `PlaytimeBudgetMeter` 的游玩时长计量器：按逻辑日累计时长，按会话上限与每日上限结束会话，并在提醒线处一次性给出提示。

公开方法签名：
NewPlaytimeBudgetMeter(cfg PlaytimeConfig) *PlaytimeBudgetMeter
Config() PlaytimeConfig
SetDay(day int64) error
BeginSession(playerID string) (PlaySession, error)
Charge(playerID string, ticks int64) (ChargeResult, error)
PauseSession(playerID string) (PlaySession, error)
ResumeSession(playerID string) (PlaySession, error)
EndSession(playerID string) (PlaySession, error)
SessionOf(playerID string) (PlaySession, bool)
UsageOf(playerID string) (int64, bool)
RemainingOf(playerID string) (int64, bool)
PlayerCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 每日上限与会话上限都必须大于零，玩家上限也必须大于零；提醒线按从大到小严格递减，每条都大于零且小于每日上限；任一条不满足时，公开方法返回 ErrInvalidConfig。
2. SetDay 必须先设定逻辑日；日期不得为负，负数返回 ErrInvalidDay，首次设定成功，同日重复设定不改变任何计数，向更早的日期移动返回 ErrDayRegress；向更晚的日期移动时，所有未结束的会话以 day_rollover 结束，用量与提醒状态清零，玩家条目保留；结束的会话保留原已计时长与原因，新会话属于新逻辑日。
3. BeginSession 要求已设定逻辑日且玩家标识非空白，否则返回 ErrDayNotSet 或 ErrInvalidPlayer；已有进行中或暂停中的会话返回 ErrSessionActive；新玩家达到玩家上限返回 ErrPlayerLimit；当日用量已达每日上限返回 ErrDayExhausted。
4. 会话状态只能取 active、paused、ended；每个玩家同一时刻最多一个会话；结束原因只能取 session_budget、daily_budget、player_end、day_rollover。
5. Charge 要求会话存在且为 active，否则返回 ErrNoSession 或 ErrSessionPaused；消耗刻度必须大于零，否则返回 ErrInvalidTicks；暂停期间不累计任何刻度。
6. 单次允许消耗的刻度取请求值、当日剩余与会话剩余三者中的最小值；用量与会话已消耗同时增加；返回本次实际消耗与当日剩余。
7. 会话已消耗达到会话上限时立即结束会话并记 session_budget；当日用量达到每日上限时结束会话并记 daily_budget；请求值大于允许值时属于部分消耗，不得当成完整消耗。
8. PauseSession 只接受 active 会话，ResumeSession 只接受 paused 会话，EndSession 把会话置为 ended 并记 player_end；对已结束或不存在的会话操作返回 ErrNoSession，重复暂停返回 ErrSessionPaused。
9. 提醒线在当日剩余小于等于阈值时触发一次，同一天同一阈值不重复；多条线无论先后触发还是被同一次消耗一起越过，都按阈值从大到小返回；跨日后提醒状态复位，但同一天内更换会话不重复触发。
10. 快照覆盖逻辑日、每个玩家的当日用量、提醒状态与最近会话；恢复时先整体校验再替换，损坏载荷返回 ErrBadSnapshot 且现有状态不变；恢复后继续消耗必须从原用量接续。
11. 并发消耗同一玩家的刻度必须原子累加，总量不超过两层上限，提醒在整批消耗中最多触发一次。
12. 所有时刻与用量都来自 SetDay 与 Charge 传入的逻辑刻度，不读系统时钟；同一状态下重复查询返回相同结果。

硬约束：每日与会话两层上限都必须封顶（上限/预算）；跨日以逻辑日推进且提醒状态复位（幂等/顺序）；并发消耗原子累加（并发/原子）；快照按原用量与提醒状态整体恢复（快照/恢复）。交付时给出跨日前后同一玩家的用量、会话状态与提醒序列三列对照，并标出哪一次消耗同时触发了多条提醒。

## 运行方式

```bash
go test ./...
```
