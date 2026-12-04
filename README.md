# batch58-go-safety-auth-11

模块路径：`gsb/batch58-go-safety-auth-11`
包名：`task`
实现文件：`assertion_counter_window.go`
用例目录：`tests/`

## 题面

凌晨的登录告警里，同一把安全密钥在两个城市同时使用，断言计数却停在同一个值；另一批账号的计数突然退回更小的数，系统照常放行，直到复制出的密钥连续登录才暴露。回放日志又发现，进程重启后计数从零重建，此前拒绝过的重放重新被接受，已标记克隆的凭据也恢复成正常，审计只能看到最后一次成功，无法回答哪一次是重放、哪一次是回退。根因是断言计数被当成一次性累加：相等计数没有与下降计数区分，克隆标记没有粘性，计数状态也没有跟凭据一起持久化。范围是 gsb/batch58-go-safety-auth-11 的 assertion_counter_window.go，包名 task，核心类型 AssertionCounterWindow，负责按凭据维护单调计数、区分重放与回退、在回退时粘性标记克隆并冻结该凭据，并提供策略、统计、快照与恢复。

公开接口：NewAssertionCounterWindow(policy CounterPolicy) *AssertionCounterWindow；Policy() CounterPolicy；Register(init CredentialInit) (CounterState, error)；Assert(a Assertion) (CounterState, error)；Status(credentialID string) (CounterState, bool)；Revoke(credentialID string) bool；CredentialCount() int；CloneCount() int；SnapshotStates() []CounterState；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() CounterStats。

故障与边界：
1. 注册时凭据 ID 为空、用户 ID 只有空白返回 ErrInvalidCredential；同一凭据 ID 再次注册返回 ErrCredentialExists，原绑定与计数不变。
2. 已登记数达到 MaxCredentials 后注册返回 ErrCredentialBudget，已有凭据的断言不受影响，CredentialCount 只统计已登记凭据。
3. 断言未登记凭据返回 ErrUnknownCredential；用户与绑定不一致返回 ErrBindingMismatch；两种拒绝都不改动计数、状态与成功断言次数，拒绝后该凭据仍可继续提交更高的计数。
4. 来值严格大于当前计数时接受，计数更新为来值，Assertions 加一，状态保持 active。
5. 与当前计数相等的非零断言返回 ErrCounterReplay，只按重放拒绝，不标记克隆，计数与 Assertions 都不变。
6. 计数下降返回 ErrCounterRegression，凭据粘性转为 cloned，计数停在原值；此后断言一律返回 ErrCredentialCloned。
7. AllowZeroCounter 为假时提交计数 0 返回 ErrCounterUnsupported，状态不变；为真时零计数可接受，连续两次零断言都成功并各记一次。
8. Revoke 对 active 返回 true 并转为 revoked，对 revoked 或未登记返回 false；吊销后断言返回 ErrCredentialRevoked。
9. Status 对未登记返回 false；SnapshotStates 按凭据 ID 升序返回状态副本，修改返回切片不影响窗口内部。
10. Stats 汇总总数与 active、cloned、revoked、成功断言数；吊销后 revoked 增加而总数不变，CloneCount 只统计克隆凭据。
11. 快照含每个凭据的计数、状态与成功断言次数；恢复后可用更大计数继续断言，克隆标记与拒绝行为保留，损坏或空字节返回 ErrBadSnapshot 且原状态不变。
12. 并发提交同一凭据的同一计数只允许一个成功，其余返回 ErrCounterReplay，成功断言只加一次，克隆数不因重放增加。

硬约束：计数比较、状态迁移与成功断言累加必须原子完成，并发不得出现两个赢家或半更新；凭据总数受 MaxCredentials 硬上限约束，超限只能整次拒绝注册；快照与恢复要保留计数、状态与成功断言次数，恢复后的单调判定与恢复前一致；重放与回退拒绝不改变任何已有状态。

验收：交回重放与回退的区分结果、克隆后的冻结行为、恢复后的继续断言结果与并发下唯一成功的结果；不得按固定凭据名或计数写死，只做本地实现。

## 运行方式

```bash
go test ./...
```
