# batch58-go-safety-auth-19

模块路径：`gsb/batch58-go-safety-auth-19`
包名：`task`
实现文件：`assertion_counter_warden.go`
用例目录：`tests/`

## 题面

登录审计里同一条凭据的断言计数器先出现四十一，随后又出现四十，两次都被接受并各自建立了会话；另一个账号在计数器持平时也登录成功。事后只能从访问日志里看出两条并发会话，凭据本身仍显示正常。更严重的是，某条凭据已被判定异常并挂起，旧断言却还能继续登录，直到人工封禁才停下。范围是模块 `gsb/batch58-go-safety-auth-19` 的文件 `assertion_counter_warden.go`，包名 `task`，核心类型 `AssertionCounterWarden`，负责凭据登记、断言计数器裁决、凭据挂起与重新启用、证据查询和快照恢复。

公开接口：
NewAssertionCounterWarden(cfg WardenConfig) *AssertionCounterWarden
Config() WardenConfig
SetNow(now time.Time)
Register(credentialID, userID string, counterSupported bool, initialCounter uint32) error
Assert(assertion Assertion) (AssertionGrant, error)
Lookup(credentialID string) (CredentialRecord, bool)
ListForUser(userID string) []CredentialRecord
Suspend(credentialID, reason string) error
Reinstate(credentialID string, floor uint32) error
Evidence() []Evidence
Stats() WardenStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 登记要求凭据标识与用户标识非空；同一凭据重复返回 ErrCredentialExists；单用户凭据数达到上限返回 ErrCredentialLimit；不支持计数器的认证器初始计数必须为零，否则返回 ErrInvalidCredential。
2. 登记成功为活跃状态，记录初始水位与登记时刻；SetNow 注入的时刻是本模块唯一时钟，登记、使用与挂起时刻都取自该时钟，不读系统时间。
3. 断言遇到未知凭据，或凭据归属与提交用户不一致，统一返回 ErrUnknownCredential，不泄露凭据归属。
4. 活跃且支持计数器的凭据，断言计数严格大于已记录水位才接受：推进水位、更新最近使用时刻、分配非空且不重复的会话标识，返回接受结果。
5. 计数等于或小于已记录水位视为克隆嫌疑：不发放会话，追加一条证据，把凭据置为挂起并返回 ErrCounterRegression；挂起后任何断言返回 ErrCredentialSuspended。
6. 不支持计数器的凭据忽略断言计数值，始终按零水位处理并正常发放会话；不得因重复零值把凭据挂起，也不得把零写成非零水位。
7. 证据包含凭据、用户、观测值、期望值、时刻与原因；证据按产生顺序保留，日志达到上限后丢弃最早证据，挂起状态不因证据淘汰而改变。
8. 手动挂起把活跃凭据置为挂起并记录原因；重复挂起保持挂起并返回成功；未知凭据返回 ErrUnknownCredential。
9. 重新启用只对挂起凭据生效：下限不得低于已记录水位，等于允许、低于返回 ErrCounterFloor 且保持挂起；成功后水位改为下限、清空挂起原因并回到活跃。
10. 按用户列出凭据只返回该用户名下记录并按凭据标识稳定排序；查询未知凭据返回 false；统计包含凭据数、挂起数、已发放会话数与证据数。
11. 同一凭据的断言裁决、水位推进、会话分配与挂起必须在同一临界区完成；并发提交同一计数的多个断言只能有一个成功，其余为回退或已挂起，不允许建立两个会话。
12. 快照包含每个凭据的归属、计数器支持标记、水位、状态、时刻、挂起原因、证据与会话序号；恢复后活跃仍活跃、挂起仍挂起，水位不重置；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：计数器推进与会话发放原子完成（并发/原子）；凭据数、单用户凭据数与证据日志有上限（上限/预算）；快照按记录整体恢复且不复活挂起状态（快照/恢复）；所有判断只依赖注入时钟与计数器，结果确定（确定性/顺序）。

交付时给出同计数并发断言的胜负与会话数、计数器回退后的挂起与证据内容，以及重新启用后旧计数再次提交的结论；所有随包检查通过，不得按固定输入写死结论。

## 运行方式

```bash
go test ./...
```
