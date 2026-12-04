# batch58-go-safety-vuln-07

模块路径：`gsb/batch58-go-safety-vuln-07`
包名：`task`
实现文件：`dangling_dns_auditor.go`
用例目录：`tests/`

## 题面

域名清单里有一条别名记录指向已被删除的对象存储桶，别名本身却一直保留；外部人员只要按同样的名字重新注册该存储桶，就能接管这个域名下的内容。现有巡检只看了第一跳别名是否存在，没有继续跟踪整条链；另一处不一致是，运维把一条确认无风险的记录加入抑制之后，抑制何时失效、失效后要不要重新判定，各处说法不同。请在一个独立模块 gsb/batch58-go-safety-vuln-07 的文件 dangling_dns_auditor.go 中，以包名 task、核心类型 DanglingDnsAuditor 实现悬空记录审计：登记解析记录与云提供商指纹，沿别名链逐跳判定终点是否可被接管。

公开接口：NewDanglingDnsAuditor(cfg DnsAuditConfig) *DanglingDnsAuditor；Config() DnsAuditConfig；SetNow(now time.Time)；RegisterRecord(record DnsRecord) error；RegisterProvider(fingerprint ProviderFingerprint) error；Audit(name string) (DnsVerdict, error)；AuditAll() ([]DnsVerdict, error)；Lookup(name string) (DnsVerdict, bool)；Suppress(name, reason string, ttl time.Duration) error；SuppressedCount() int；RecordNames() []string；Chain(name string) ([]string, error)；Stats() AuditStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 记录名与目标按小写、去掉末尾点归一；名字为空、类型不是 CNAME 或 A、目标为空返回 ErrInvalidRecord。
2. 同一名字同一类型再次登记视为覆盖；目标相同不改变已有结论，目标不同替换目标并使该名字已有结论失效；不同名字或不同记录类型并存。
3. 记录条数达到上限后新登记返回 ErrRecordBudget，已有记录仍可覆盖；提供商指纹后缀为空或提供商名为空返回 ErrInvalidProvider。
4. 审计未知名字返回 ErrRecordNotFound；记录存在但没有别名时，以记录名本身作为链终点。
5. 别名链从记录名开始逐跳前进；环返回 ErrResolutionLoop，跳数超过上限返回 ErrChainTooLong，两种情况都不保存结论。
6. 每次审计有独立的查询预算，每前进一跳消耗一次；预算用完时结论为不可判并在原因中写明预算耗尽，不返回错误。
7. 终点存在地址记录时结论为安全；终点不存在地址记录时，只有命中已登记提供商的未占用后缀才判可接管。
8. 提供商后缀按点分隔的域名边界匹配，终点等于后缀或位于其后一级或多级域名之下才算命中；命中的提供商已在用则结论为安全。
9. 没有命中任何提供商指纹时结论为不可判；结论按名字保存，重复审计覆盖旧结论，查询返回副本。
10. 抑制要求记录存在、理由非空、抑制时长大于零，记录不存在返回 ErrRecordNotFound，理由为空或时长不大于零返回 ErrInvalidRecord，并受抑制条数上限约束；抑制期内结论显示为已抑制，记录与指纹都不删除。
11. 快照保存记录、指纹、结论、抑制的绝对到期时刻与查询计数；恢复是整体替换，恢复后同一名字的查询与再审计结果一致。
12. 快照损坏返回 ErrBadSnapshot 且现有内容不变；同一名字并发审计得到相同结论，统计中的记录数、提供商数与结论数不重复计数。

硬约束：链遍历严格按跳序推进，同一输入重复审计得到相同结论；单次审计的查询预算按次重置，上一次审计耗尽不影响下一次；记录条数、抑制条数与链跳数都有上限，超限按上面口径拒绝或降为不可判；抑制按绝对到期时刻判断，到期后要重新审计才更新结论。交付时给出三条记录的链终点与结论：命中未占用后缀、命中已占用后缀、未命中任何提供商。

## 运行方式

```bash
go test ./...
```
