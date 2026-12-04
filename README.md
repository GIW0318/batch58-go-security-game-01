# batch58-go-safety-auth-12

模块路径：`gsb/batch58-go-safety-auth-12`
包名：`task`
实现文件：`otp_counter_warden.go`
用例目录：`tests/`

## 题面

同一枚一次性口令在有效窗口内被提交两次，两次都通过了核验；一台设备时钟快出二十多步后，用户再也无法登录，而服务端也没有任何重同步入口。范围是 gsb/batch58-go-safety-auth-12 的 otp_counter_warden.go，包名 task，核心类型 OtpCounterWarden，负责凭据登记、计数器高水位、漂移窗口、失败锁定、双步重同步与审计历史。

公开接口：NewOtpCounterWarden(cfg OtpConfig, verify VerifyFunc) *OtpCounterWarden；Config() OtpConfig；SetCurrentStep(step int)；CurrentStep() int；Enroll(credentialID string, startStep int) error；Verify(proof OtpProof) (OtpResult, error)；StepState(credentialID string) (OtpState, bool)；Resync(first, second OtpProof) (ResyncResult, error)；Revoke(credentialID string) int；Unlock(credentialID string) error；UsedSteps(credentialID string) []int；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. Enroll 只接受非空凭据标识和非负起始步；空标识或负起始步返回 ErrInvalidCredential；重复登记返回 ErrCredentialExists；登记后高水位为起始步减一，失败数为 0，起始步只作为登记基线，不校验服务器当前步。
2. SetCurrentStep 设置服务器参考步；CurrentStep 返回该值；核验与重同步都以它为基准，不读取系统时钟。
3. Verify 先校验凭据标识非空、步为正且口令非空，否则返回 ErrInvalidProof；再拒绝未登记凭据 ErrUnknownCredential、已撤销凭据 ErrCredentialRevoked、已锁定凭据 ErrCredentialLocked。
4. 步必须落在当前步减 DriftSteps 到当前步加 DriftSteps 的闭区间；窗口外返回 ErrStepOutOfWindow；步小于或等于高水位返回 ErrStepReplayed；这两种拒绝都要计入失败数。
5. 口令校验由构造时传入的 VerifyFunc 完成；校验失败返回 ErrCodeMismatch；累计失败达到 MaxFailures 时立即锁定并返回 ErrCredentialLocked；锁定后正确口令也不能通过。
6. 核验成功把高水位推进到该步、失败数清零，并把该步追加到有界历史；历史只保留最近 HistoryLimit 条且不重复；UsedSteps 返回副本。
7. 锁定只能由 Unlock 清除；Unlock 对未锁定凭据也成功且不改变高水位；撤销是终态，Revoke 首次返回 1，再次返回 0，撤销后 Verify 返回 ErrCredentialRevoked。
8. 撤销后同一标识重新登记必须返回 ErrCredentialRevoked；已用步历史不得超过上限，也不能因重复提交增长。
9. Resync 要求两个凭据标识一致、口令各自通过校验、第二步严格等于第一步加一，否则返回 ErrResyncMismatch；第一步小于或等于高水位返回 ErrStepReplayed。
10. 重同步只处理超前漂移：第一步必须在正常漂移窗口之外，第二步不得超过当前步加 ResyncAhead，否则返回 ErrResyncWindow；成功把高水位直接推进到第二步并清零失败数。
11. Snapshot 导出当前步、所有凭据的高水位、失败数、锁定、撤销与历史；Restore 整体替换，非法快照返回 ErrBadSnapshot 且保留原状态；锁定与失败数在恢复后保持，历史按接受顺序保存。
12. 所有核验、重同步与撤销在同一临界区完成；同一凭据同一未来步的并发核验只能有一个成功，其余返回 ErrStepReplayed。

硬约束：并发与原子（核验和撤销互斥）；幂等与顺序（高水位只升不降，重复步必拒）；上限与预算（漂移窗口、重同步前向范围、失败上限与历史长度均为硬上限）；快照与恢复（锁定与失败计数整体保存）。

验收：交回可构建的模块与测试；全部用例通过；不得修改用例、跳过或按固定输入写死；并发核验与快照恢复自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
