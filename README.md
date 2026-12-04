# batch58-go-safety-auth-07

模块路径：`gsb/batch58-go-safety-auth-07`
包名：`task`
实现文件：`assertion_counter_guard.go`
用例目录：`tests/`

## 题面

同一把安全密钥被复制到两台设备后，签名计数器出现回退，服务端仍接受登录；计数器为 0 的硬件密钥被误判为异常并锁死；两次并发断言携带相邻计数，服务端把两次都当成有效，审计里出现两条成功记录。现有实现只比较本次计数是否大于零，既没有异常预算，也没有重新登记后的世代隔离。需要把凭据登记、计数单调、异常隔离与快照恢复收敛为可审计的状态机。范围是 gsb/batch58-go-safety-auth-07 的 assertion_counter_guard.go，包名 task，核心类型 AssertionCounterGuard，负责凭据登记、断言校验、异常累计、隔离与快照。

公开接口：
NewAssertionCounterGuard(cfg CounterConfig) (*AssertionCounterGuard, error)
Config() CounterConfig
Register(req RegisterRequest) (CredentialState, error)
Verify(assertion Assertion) (VerifyResult, error)
ReRegister(credentialID string, counter uint32) (CredentialState, error)
Revoke(credentialID string) error
ClearQuarantine(credentialID string, counter uint32) (CredentialState, error)
State(credentialID string) (CredentialState, bool)
Epoch(credentialID string) (uint64, bool)
AnomalyCount(credentialID string) int
Stats() CounterStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求异常预算大于零、单次计数跳增上限至少为 1，否则返回 ErrInvalidConfig。
2. Register 要求凭据标识、用户标识与租户标识都非空，否则返回 ErrInvalidCredential；标识重复返回 ErrCredentialExists；新凭据世代为 1、状态为活跃、最后计数等于登记基线、异常数为 0。
3. Verify 的拒绝顺序固定：未知凭据返回 ErrUnknownCredential，世代不符返回 ErrEpochMismatch，已撤销返回 ErrCredentialRevoked，已隔离返回 ErrCredentialQuarantined，最后才比较计数。
4. 计数大于最后计数且跳增不超过上限时接受，推进最后计数，返回上一次计数与本次计数；只有接受的断言计入统计。
5. 计数相等或更低时返回 ErrCounterRegression 并累计一次异常，不改变最后计数；异常数达到预算时凭据转为隔离，本次仍返回计数回退，之后返回已隔离。
6. 单次跳增超过上限返回 ErrCounterJump 并累计一次异常；异常预算尚未耗尽时凭据保持活跃，可以继续校验。
7. 最后计数为 0 表示认证器不支持计数，此后任何断言都接受，并且不累计异常。
8. ReRegister 只对已知且未撤销的凭据生效；世代加一、基线替换为给定值、状态回到活跃、异常清零；未知返回 ErrUnknownCredential，已撤销返回 ErrCredentialRevoked。
9. 重新登记后，旧世代的迟到断言即使计数更高也按世代不符拒绝，并且不得改变新世代的最后计数或异常数。
10. Revoke 把凭据置为已撤销，重复调用不报错，未知返回 ErrUnknownCredential；ClearQuarantine 只对未撤销凭据生效，恢复活跃、替换基线并清零异常。
11. Verify 的判定与计数推进必须原子：并发提交相同计数时只有一个成功，其余返回 ErrCounterRegression，统计中的接受断言只增加一次，异常数等于并发数减一。
12. 快照包含配置、每个凭据的世代、状态、最后计数、异常数与接受断言总数；恢复后状态与校验结论一致；损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：断言校验与计数推进必须原子（并发/原子）；异常预算与跳增上限同时生效（上限/预算）；计数只允许单调增加（幂等/顺序）；快照恢复不得让已隔离凭据回到活跃（快照/恢复）。

交付时给出一次计数回退前后的凭据状态，以及重新登记后旧世代断言的结论；随包测试全部通过，不得修改测试、跳过或按固定输入写死；只做本地实现，仅依赖标准库。

## 运行方式

```bash
go test ./...
```
