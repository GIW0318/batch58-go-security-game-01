# batch58-go-safety-auth-18

模块路径：`gsb/batch58-go-safety-auth-18`
包名：`task`
实现文件：`credential_screening_gate.go`
用例目录：`tests/`

## 题面

口令设置接入泄露凭据筛查后出现异常：前缀分片尚未加载时，筛查直接把口令放行；一次筛查通过后凭据被提交两次，第二次没有有效结论却写入了新版本；分片已经换成新一代，先前签发的筛查结论仍被当作有效。需要在模块 `gsb/batch58-go-safety-auth-18` 的文件 `credential_screening_gate.go` 中实现包名 `task`、核心类型 `CredentialScreeningGate` 的凭据筛查闸门：装载分片、按摘要前缀筛查、签发一次性结论、提交结论，并在分片换代与结论到期之间保持一致。

公开接口：
NewCredentialScreeningGate(cfg ScreeningConfig) *CredentialScreeningGate
Config() ScreeningConfig
SetNow(now time.Time)
LoadShard(shard CorpusShard) error
ShardStatus(prefix string) (ShardInfo, bool)
ShardCount() int
Screen(req ScreeningRequest) (ScreeningTicket, error)
Commit(ticketID string) (ScreeningDecision, error)
TenantTicketCount(tenantID string) int
SweepExpired() int
Stats() ScreeningStats
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 装载分片要求前缀是小写十六进制且长度等于配置前缀长度，代际至少为 1，条目后缀长度匹配且计数为正，任一不满足返回 `ErrShardInvalid`；前缀重复时新代际必须严格大于当前代际，否则返回 `ErrShardStale`。
2. 已缓存的前缀数量达到上限时，装载新前缀返回 `ErrShardBudget`，不驱逐任何已有分片；相同前缀的更高代际替换旧分片。
3. 筛查要求租户、主体、口令与请求标识非空，所需代际至少为 1；口令按 SHA-256 摘要拆成前缀与后缀，前缀未装载或已装载代际低于所需代际时返回 `ErrShardUnavailable`。
4. 同一租户下同一请求标识只能签发一张结论，重复返回 `ErrRequestExists`，且不增加该租户的未提交结论数。
5. 后缀命中且计数达到阈值时返回 `ErrCredentialCompromised`，不签发结论，拦截计数加一；计数低于阈值视为通过；通过时签发一次性结论，结论带租户、主体、前缀、代际、签发时刻与到期时刻。
6. 租户未提交结论数达到上限时，通过筛查也必须返回 `ErrTenantQuota`；被判定为泄露的请求不占用未提交结论名额。
7. 提交结论按顺序判定：未知结论返回 `ErrTicketNotFound`；已提交返回 `ErrTicketConsumed`；已到到期时刻返回 `ErrTicketExpired`；分片已被更高代际替换或已不存在返回 `ErrTicketStale`；通过后标记已提交并返回允许结论。
8. 同一结论的并发提交只有一个成功，其余返回 `ErrTicketConsumed`，不允许出现两个成功结论。
9. 分片换成更高代际时，该前缀名下尚未提交的结论全部失效，之后提交返回 `ErrTicketStale`；已提交结论不受影响。
10. 同一代际重复装载不算换代，返回 `ErrShardStale`；代际只能前进不能后退。
11. 到期清扫移除已到期的未提交结论并归还租户名额，返回移除数量；已提交结论不参与清扫；重复清扫返回零。
12. 快照覆盖分片条目与代际、未提交与已提交结论、请求标识、租户计数与统计；恢复后结论状态与分片代际保持原值，损坏载荷返回 `ErrBadSnapshot` 且现有内容不变。

硬约束：结论签发与租户名额扣减同一步完成（并发/原子）；请求标识与结论提交一次性（幂等/顺序）；分片数量与租户未提交结论数各有上限（上限/预算）；分片换代使未提交结论失效、快照恢复保留代际事实（快照/恢复）。交付时给出泄露命中、先后两次提交与分片换代后提交三组输入下的错误码和租户未提交结论数。

## 运行方式

```bash
go test ./...
```
