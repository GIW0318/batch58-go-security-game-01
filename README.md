# batch58-go-safety-auth-02

模块路径：`gsb/batch58-go-safety-auth-02`
包名：`task`
实现文件：`workload_identity_broker.go`
用例目录：`tests/`

## 题面

工作负载身份接入在轮换时出现三类异常：同一工作负载重新取证后，旧凭据仍能通过校验，两个代际同时活跃；节点代理提交的证据已超过允许年龄，仍被用来签发凭据；禁用某个证据来源后，之前由它签发的凭据被连带判为失效，运行中的任务被迫中断。需要在模块 gsb/batch58-go-safety-auth-02 的文件 workload_identity_broker.go 中实现包名 task、核心类型 WorkloadIdentityBroker 的工作负载身份凭据签发与校验，按活动策略与证据来源新鲜度签发短时凭据，并在重新取证时用新代际取代旧凭据。

公开接口：
NewWorkloadIdentityBroker(cfg AttestConfig) (*WorkloadIdentityBroker, error)
Config() AttestConfig
SetNow(now time.Time)
RegisterPolicy(policyID string, required []Selector, maxTTLSeconds int) error
SetActivePolicy(policyID string) error
RegisterEvidenceSource(sourceID string, maxAgeSeconds int) error
DisableEvidenceSource(sourceID string) error
Attest(req AttestRequest) (Credential, error)
Verify(presented PresentedCredential) (Credential, error)
Revoke(credentialID string, reason string) error
RevokeByWorkload(workloadID string) int
Lookup(credentialID string) (Credential, bool)
ActiveCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 信任域、全局最长有效时长、最大选择器数、最大证据年龄与工作负载上限必须合法，非法配置返回配置错误。
2. 策略标识非空且不重复，必需选择器至少一个、键不重复且数量不超过上限，策略有效时长不超过全局上限；切换活动策略要求目标已登记。
3. 证据来源标识非空且不重复，允许年龄为正且不超过全局上限；禁用来源要求已登记，重复禁用保持幂等。
4. 取证要求存在活动策略、来源已登记且未禁用、工作负载标识与证据标识非空；失败分别返回对应错误。
5. 选择器数量不超过上限、键不重复；策略的全部必需选择器都要在证据中以相同键值出现，多余选择器允许，缺失或值不符返回选择器不匹配。
6. 证据签发时刻不得晚于当前时刻超过允许偏移，且当前时刻减证据签发时刻不得超过来源允许年龄与全局上限的较小值；超龄返回证据过期。
7. 有效时长为 1 到全局上限与策略上限的较小值之间；同一工作负载连续取证时新凭据代际加一，旧活跃凭据转为已取代，旧代际立即不能通过校验。
8. 取证成功返回的凭据包含凭据标识、工作负载标识、身份名、选择器快照、代际、签发与到期时刻；身份名由信任域与工作负载标识确定，返回副本。
9. 校验顺序固定：未知凭据返回不存在；工作负载或身份不符返回绑定不匹配；已吊销返回已吊销；已取代返回已取代；到达或超过到期时刻返回已过期。
10. 吊销要求凭据存在且尚未吊销，原因为非空；重复吊销返回已吊销；吊销是终态，不改变其他代际记录；按工作负载吊销只统计当前活跃凭据，已取代的不计入。
11. 切换活动策略与禁用证据来源只影响之后的取证，已经签发的凭据按签发时的策略与选择器快照继续校验到到期；重新启用不在本模块范围内。
12. 快照覆盖策略、活动策略、证据来源、凭据记录与每个工作负载的下一个代际；恢复后取证从下一代继续，损坏载荷返回快照错误且保留现有状态；时间只来自注入时钟。

硬约束：同一工作负载的代际递增、旧代取代与吊销在同一临界区完成（并发/原子）；重复吊销与重复禁用幂等（幂等/顺序）；选择器数量、证据年龄、凭据有效时长与工作负载数量有上限（上限/预算）；快照恢复保留代际与吊销事实（快照/恢复）。交付时给出重新取证、超龄证据与禁用来源三组输入下的错误码、代际、活跃计数与旧凭据校验结论。

## 运行方式

```bash
go test ./...
```
