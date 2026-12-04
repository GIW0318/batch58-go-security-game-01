# batch58-go-safety-vuln-06

模块路径：`gsb/batch58-go-safety-vuln-06`
包名：`task`
实现文件：`secret_exposure_registry.go`
用例目录：`tests/`

## 题面

凭据扫描在一轮推送里同时命中了同一把凭据泄露的三个文件，结果却生成三条互不关联的暴露记录，处置时只吊销了其中一条；被人工标记为误报的位置在下一轮扫描又回到可见列表；针对某个目录的压制已经到期，扫描结果仍被隐藏。请在模块 gsb/batch58-go-safety-vuln-06 的文件 secret_exposure_registry.go 中实现包名 task、核心类型 SecretExposureRegistry 的凭据暴露登记模块：按凭据指纹合并发现位置，维护未验证、已验证、已忽略、已吊销四种结论，并用带绝对到期时刻的路径压制决定哪些位置可见。

公开接口：
NewSecretExposureRegistry(cfg ExposureConfig) *SecretExposureRegistry
Config() ExposureConfig
SetNow(now time.Time)
Report(f Finding) (Exposure, error)
Lookup(fingerprint string) (Exposure, bool)
Locations(fingerprint string) []Location
Verify(fingerprint string, v Verification) (Exposure, error)
Revoke(fingerprint string) (Exposure, error)
Suppress(s Suppression) error
RemoveSuppression(id string) error
ActiveFindings() []Exposure
SweepExpired() int
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() ExposureStats

需要落地的行为：
1. 发现记录的规则编号、指纹、路径、提交编号都不能为空白，行号必须大于零；否则返回 ErrInvalidFinding。
2. 同一指纹只保留一条暴露记录；指纹相同但规则编号不同返回 ErrFingerprintConflict；完全相同的路径、行号与提交编号重复上报时幂等返回，不推进修订号。
3. 同一指纹下出现新的位置时合并到原记录，修订号加一；暴露记录总数与单条记录的位置数各有上限，超过分别返回 ErrExposureLimit 与 ErrLocationLimit。
4. Verify 要求证据非空，否则返回 ErrInvalidEvidence；有效结论把记录推进到已验证，无效结论推进到已忽略，两者都推进修订号并登记证据。
5. Revoke 只允许对已验证记录执行，未验证返回 ErrNotVerified；重复吊销返回 ErrExposureRevoked；已吊销记录是终态，同一指纹的新发现保持已吊销且不追加位置。
6. 已忽略记录同样是终态，再次上报同一指纹不改变结论与修订号；对已忽略记录再次验证返回 ErrExposureDismissed。
7. 压制规则编号唯一；规则编号、路径前缀不能为空白，到期时刻必须严格晚于当前逻辑时刻，否则返回 ErrInvalidSuppression；重复编号返回 ErrSuppressionExists。
8. 一条位置被压制，当且仅当压制规则的规则编号等于暴露记录的规则编号或为星号，路径以前缀匹配，且当前时刻早于压制到期时刻；被压制的位置仍保留在 Locations 中。
9. ActiveFindings 只返回未验证或已验证、且至少有一个位置当前可见的记录，并按指纹升序给出；压制的可见性必须在每次查询时按绝对到期时刻重新判断，不能只依赖清理动作。
10. SweepExpired 移除已到期的压制并返回条数，重复清理返回零；清理不得改写暴露记录及其位置。
11. 快照覆盖暴露记录的状态、修订号与全部位置，以及压制规则的绝对到期时刻和计数；恢复后这些内容与快照时一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 上报、验证、压制与可见性查询在同一临界区内裁决；重复请求不推进修订号，修订号只随位置追加或结论变化单调增加，统计计数用于审计。

硬约束：上报与验证幂等且修订号单调（幂等/顺序）；暴露总数与位置数受上限约束（上限/预算）；压制按绝对到期时刻判断（确定性）；快照整体恢复且保留终态（快照/恢复）。
交付时给出同一指纹多位置合并后的修订与可见集合，以及压制到期前后 ActiveFindings 的差异；可见集合要能由指纹、路径与逻辑时刻复现，不能按样例写死。

## 运行方式

```bash
go test ./...
```
