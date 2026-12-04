# batch58-go-safety-auth-04

模块路径：`gsb/batch58-go-safety-auth-04`
包名：`task`
实现文件：`password_history_guard.go`
用例目录：`tests/`

## 题面

某账号在改密页连续提交，系统只比较了当前口令，用户把三天前用过的旧口令原样填回也能通过；有人在一分钟内连续改密，历史里只留下最后一次；管理员重置之后，用户又能立刻把重置前的口令设回来；另一个账号的改密刻度比上一次还早，系统照样接受并覆盖了历史。请在模块 `gsb/batch58-go-safety-auth-04` 的文件 `password_history_guard.go` 中实现包名 `task`、核心类型 `PasswordHistoryGuard` 的口令历史守卫：按用户保存最近若干次退役摘要，用严格递增的逻辑刻度约束改密顺序。

公开方法签名：
NewPasswordHistoryGuard(cfg PasswordConfig) *PasswordHistoryGuard
Config() PasswordConfig
Register(userID, digest string, tick int64) (PasswordRecord, error)
Change(userID, digest string, tick int64) (PasswordRecord, error)
ForceReset(userID, digest string, tick int64) (PasswordRecord, error)
RecordOf(userID string) (PasswordRecord, bool)
HistoryOf(userID string) ([]string, error)
NeedsChange(userID string, tick int64) (bool, error)
ExpiredUsers(tick int64) []string
UserCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 历史深度至少为一，最短等待与最长存活都不得为负，用户上限至少为一；最长存活大于零时必须严格大于最短等待；任一条不满足时，公开方法返回 ErrInvalidConfig。
2. Register 要求用户标识与摘要都非空白、刻度非负，否则分别返回 ErrInvalidUser、ErrInvalidDigest、ErrInvalidTick；用户已存在返回 ErrUserExists，达到用户上限返回 ErrUserLimit；首次登记代号为一、历史为空、改密刻度取传入值。
3. Change 的判定顺序固定：先校验用户、摘要与刻度，再定位用户并返回 ErrUserNotFound；刻度不大于上次改密刻度返回 ErrTickOrder；摘要等于当前摘要或仍在历史中返回 ErrReuse；距上次改密不足最短等待返回 ErrTooSoon；全部通过后才写入。
4. 写入时把原当前摘要追加进历史，历史只保留最近指定条数，超出的最旧摘要被遗忘；当前摘要替换为新摘要，代号加一，改密刻度更新为本次刻度。
5. 当前摘要与历史中的摘要都不得复用；已被遗忘的摘要可以再次使用。历史深度只统计退役摘要，当前摘要不占历史名额。
6. 最短等待按刻度差判定，差值大于等于最短等待才允许改密，恰好达到边界的改密必须放行。
7. ForceReset 跳过最短等待，但仍要求刻度严格递增、摘要不在当前与历史中；重置保留原历史，不因管理员操作而清空，并累计强制重置次数。
8. 最长存活大于零时，刻度差大于等于最长存活即需要改密；传入刻度早于上次改密刻度时返回不需要改密；ExpiredUsers 按用户标识字典序返回全部需要改密的用户；到期只影响判定结果，不清空历史也不推进代号。
9. HistoryOf 只返回退役摘要，按最旧到最新排列，长度不超过历史深度；未知用户返回 ErrUserNotFound。
10. 快照覆盖全部用户的当前摘要、历史、代号、改密刻度与强制重置次数；恢复后历史与老化判定必须一致；损坏载荷返回 ErrBadSnapshot 且现有记录不变。
11. 同一用户的并发改密在同一刻度只能有一个成功，其余必须返回 ErrTickOrder；不同用户的并发操作互不影响。
12. 所有刻度都是调用方传入的逻辑值，不读系统时钟；同一状态下重复查询返回相同记录副本，外部修改返回的历史切片不得影响内部状态。

硬约束：改密刻度严格递增且同一刻度只有一个赢家（顺序/幂等、并发/原子）；历史深度是硬上限且只保留最近退役摘要（上限/预算）；快照整体替换且损坏时不改动现有记录（快照/恢复）。交付时给出同一用户连续改密的摘要序列、每次代号与历史窗口，并指出哪一次因复用被拒、哪一次因等待不足被拒。

## 运行方式

```bash
go test ./...
```
