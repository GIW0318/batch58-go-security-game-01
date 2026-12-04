# batch58-go-safety-auth-16

模块路径：`gsb/batch58-go-safety-auth-16`
包名：`task`
实现文件：`token_pin_guard.go`
用例目录：`tests/`

## 题面

硬件令牌的 PIN 校验连续出现事故：一枚令牌在连续输错后仍能继续尝试，返回的剩余次数每次都停在原值；一枚已进入锁定状态的令牌，持有人输入正确 PIN 也被放行；两个修改 PIN 的请求带着同一请求标识同时到达，PIN 被改写两次，后一次覆盖了前一次。需要在模块 `gsb/batch58-go-safety-auth-16` 的文件 `token_pin_guard.go` 中实现包名 `task`、核心类型 `TokenPinGuard` 的令牌 PIN 与 PUK 守卫：登记令牌、校验 PIN、修改 PIN、用 PUK 解锁、管理员重置、退役令牌，并在锁定与恢复之间保持一致。

公开接口：
NewTokenPinGuard(cfg PinPolicy) *TokenPinGuard
Config() PinPolicy
SetNow(now time.Time)
EnrollToken(tokenID, pin, puk string) error
VerifyPIN(tokenID, pin string) (VerifyResult, error)
ChangePIN(tokenID, oldPIN, newPIN, requestID string) (TokenRecord, error)
UnblockWithPUK(tokenID, puk, newPIN, requestID string) (TokenRecord, error)
AdminReset(tokenID, newPIN, requestID string) (TokenRecord, error)
RetireToken(tokenID string) error
InspectToken(tokenID string) (TokenRecord, error)
TokenCount() int
Stats() GuardStats
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 登记要求令牌标识、PIN、PUK 都非空，PIN 与 PUK 长度在配置下限与上限之间；令牌标识为空返回 `ErrInvalidToken`，PIN 或 PUK 为空或长度不合规返回 `ErrInvalidSecret`，标识重复返回 `ErrTokenExists`；记录只保存摘要，初始状态为 active，两个失败计数都为零。
2. 校验顺序固定：未知令牌返回 `ErrTokenNotFound`；已退役返回 `ErrTokenRetired`；PUK 已锁返回 `ErrPUKLocked`；PIN 已锁返回 `ErrPINLocked`；PIN 不符则失败计数加一，返回 `ErrPINMismatch` 并给出剩余次数；PIN 正确则清零 PIN 失败计数并记录本次校验时刻。
3. PIN 失败计数达到配置上限时，本次校验返回 `ErrPINLocked`，令牌转为 PIN 锁定；锁定后即使输入正确 PIN 也不得放行。
4. 修改 PIN 要求令牌处于 active、旧 PIN 正确、新 PIN 长度合规且与旧 PIN 不同；旧 PIN 不符返回 `ErrPINMismatch`，新 PIN 与旧 PIN 相同返回 `ErrInvalidSecret`；锁定状态按锁定类型返回 `ErrPINLocked` 或 `ErrPUKLocked`；成功后 PIN 版本加一，并清零 PIN 失败计数。
5. 每次修改、解锁、管理员重置都携带请求标识；同一请求标识只能生效一次，重复返回 `ErrRequestExists` 且不改变任何状态，即使新旧 PIN 不同也一样。
6. PUK 解锁只在 PIN 锁定状态可用；PUK 不符时 PUK 失败计数加一并返回 `ErrPUKMismatch`，达到上限转为 PUK 锁定；解锁成功把状态恢复为 active、设置新 PIN、清零 PIN 失败计数。
7. PUK 锁定后只能由管理员重置解除；管理员重置在 active、PIN 锁定、PUK 锁定三种状态下都可用，成功清零两个失败计数并设置新 PIN；已退役令牌拒绝重置。
8. 退役是终态：退役后校验、修改、PUK 解锁、管理员重置都被拒绝并返回 `ErrTokenRetired`；重复退役返回成功且不改变状态；Stats 按 active、PIN 锁定、PUK 锁定、退役四类计数。
9. 失败次数不会随时间自动衰减，SetNow 只影响记录时刻与判定所用当前时间；同一令牌的连续失败必须跨任意时间间隔累计。
10. PUK 解锁成功后，PUK 的失败计数也一并清零，而不是只清 PIN 失败计数。
11. 同一请求标识的并发修改只能有一个成功，其余返回 `ErrRequestExists`；PIN 只能按获胜请求改写一次；校验、计数更新与状态迁移在同一临界区内完成。
12. 快照覆盖摘要、状态、两个失败计数、PIN 版本、校验与退役时刻、已用请求标识；恢复后锁定状态与计数保持原值，损坏载荷返回 `ErrBadSnapshot` 且现有内容不变。

硬约束：校验与失败计数、锁定迁移同一步完成（并发/原子）；请求标识一次性且退役为终态（幂等/顺序）；PIN 与 PUK 尝试次数各有上限（上限/预算）；快照恢复保留锁定与计数事实（快照/恢复）。交付时给出连续输错到锁定、PUK 解锁后旧新 PIN 的判定，以及同一请求标识并发修改的胜者与最终状态。

## 运行方式

```bash
go test ./...
```
