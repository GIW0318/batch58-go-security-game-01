# batch58-go-safety-net-04

模块路径：`gsb/batch58-go-safety-net-04`
包名：`task`
实现文件：`sct_policy_guard.go`
用例目录：`tests/`

## 题面

证书链校验在几个站点上给出相反结论：同一个证书，有的节点认为时间戳数量足够，有的节点把同一运营方下的两个日志算成两个独立来源；日志被撤销后，撤销前签发的戳记也被一起判为无效，证书突然从合规变成不合规；还有戳记的签发时刻晚于证书到期时刻，却被计入有效数量。请在模块 `gsb/batch58-go-safety-net-04` 的文件 `sct_policy_guard.go` 中实现包名 `task`、核心类型 `SctPolicyGuard` 的签名证书时间戳策略守卫：登记可信日志、收集戳记，并在评估时按数量、运营方与时刻三重口径给出结论。

公开方法签名：
NewSctPolicyGuard(cfg SctConfig) *SctPolicyGuard
Config() SctConfig
RegisterLog(logID, operator string) (CertificateLog, error)
RevokeLog(logID string, tick int64) (CertificateLog, error)
LogOf(logID string) (CertificateLog, bool)
Submit(certID string, sct SignedCertificateTimestamp) error
Count(certID string) int
Evaluate(certID string, nowTick, certNotAfterTick int64) (SctVerdict, error)
LogCount() int
RevokedLogCount() int
CertCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 最少戳记数、最少运营方数、日志上限与单证书戳记上限都必须大于零；最少运营方数不得超过最少戳记数，单证书戳记上限不得小于最少戳记数，日志上限也不得小于最少戳记数；任一条不满足时，公开方法返回 ErrInvalidConfig。
2. RegisterLog 要求日志标识与运营方都非空白，否则返回 ErrInvalidLog；重复登记返回 ErrLogExists；达到日志上限返回 ErrLogLimit；新日志的撤销刻度为零，表示仍然可信。
3. RevokeLog 要求刻度大于零，否则返回 ErrInvalidTick；未知日志返回 ErrLogNotFound；重复撤销返回 ErrLogRevoked；成功后记录撤销刻度，之后签发的戳记不再可信。
4. Submit 要求证书标识非空白、日志已登记、签名状态为 valid、戳记时刻非负，否则分别返回 ErrInvalidCert、ErrUnknownLog、ErrInvalidSignature、ErrInvalidTimestamp。
5. 同一证书同一日志只能提交一条戳记，重复返回 ErrDuplicateSct；每张证书的戳记条数达到上限返回 ErrSctLimit；重复判定先于上限判定。
6. Evaluate 要求证书标识非空白、当前刻度与证书到期刻度都非负，否则返回 ErrInvalidCert 或 ErrInvalidRequest；没有任何戳记的证书返回 ErrCertNotFound；评估不修改任何状态。
7. 一条戳记只有同时满足以下条件才计入：戳记时刻不大于当前刻度、不大于证书到期刻度、且日志在该时刻仍可信，也就是撤销刻度为零或戳记时刻严格小于撤销刻度；当前刻度与到期刻度按闭区间比较，撤销刻度按半开区间比较，等于撤销刻度的那条戳记不计入。
8. 有效戳记按不同日志计数，日志按运营方去重；有效戳记数达到最少戳记数并且运营方数达到最少运营方数时结论为通过；两个门槛缺一不可。
9. 结论不通过时原因去重并按字典序返回，取值只能来自 future_timestamp、after_expiry、revoked_log、insufficient_scts、insufficient_operators；结论通过时原因必须为空。
10. 撤销日志不删除已经提交的戳记，Count 返回的条数不因撤销而减少；撤销前签发的戳记继续参与有效戳记数与运营方去重，撤销后签发的不参与。
11. 同一证书同一日志的并发提交只能成功一次，其余返回 ErrDuplicateSct；日志登记、撤销与提交互斥完成。
12. 快照覆盖全部日志、撤销刻度与每张证书的戳记；恢复后评估结论、日志数与证书数必须一致；损坏载荷返回 ErrBadSnapshot 且现有登记与戳记不变。

硬约束：同一日志同一证书只能有一条戳记（顺序/幂等）；日志与戳记数量都有硬上限（上限/预算）；并发提交只有一个成功者（并发/原子）；快照整体替换且损坏时不改动现有状态（快照/恢复）。交付时给出同一证书在日志撤销前后的有效戳记数、运营方数与原因列表，并标出撤销时刻前后的两条戳记分别得到什么结论。

## 运行方式

```bash
go test ./...
```
