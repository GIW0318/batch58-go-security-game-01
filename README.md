# batch58-go-safety-vuln-08

模块路径：`gsb/batch58-go-safety-vuln-08`
包名：`task`
实现文件：`subdomain_takeover_watch.go`
用例目录：`tests/`

## 题面

一条已经下线的业务域名仍指向第三方托管端点，解析结果正常，访问却落到陌生页面，这是外部攻击者接管品牌的常见入口，现有防护却只按解析是否成功判断；同一轮观测里，另一个域名只是供应商返回了默认占位页，却被误报为已经被接管。排查还发现，较旧的观测轮次在较新的轮次之后到达，把已经确认的接管结论覆盖回安全；而一条归属声明到期后，历史结论没有变化，新的观测却仍按已归属处理。范围是 gsb/batch58-go-safety-vuln-08 的 subdomain_takeover_watch.go，包名 task，核心类型 SubdomainTakeoverWatch，负责供应商画像、归属声明、观测归并、结论分级、确认压制与快照恢复。

公开接口：NewSubdomainTakeoverWatch(cfg WatchConfig) *SubdomainTakeoverWatch；Config() WatchConfig；SetNow(now time.Time)；RegisterProvider(p ProviderProfile) error；ClaimTarget(target string, until time.Time) error；Observe(obs DNSObservation) (Finding, error)；Inspect(name string) (Finding, bool)；Acknowledge(name string, until time.Time) (bool, error)；ReleaseAck(name string) bool；SweepExpired() int；ListFindings() []Finding；FindingCount(status string) int；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 供应商后缀去空格、去首尾点并转小写后必须非空，重复后缀返回 ErrProviderExists；登记保存可声明性、页面指纹与启用状态。
2. 归属声明的目标同样归一化；到期时刻必须晚于当前时刻，且不得超过当前时刻加 MaxClaimWindow；同一目标再次声明只允许延长，缩短返回 ErrClaimShortened。
3. 观测要求名称非空、轮次大于零，否则 ErrInvalidRequest；同一名称只接受严格更大的轮次，较小或相等轮次不改变任何证据与结论，直接返回当前结论。
4. 没有 CNAME 的记录结论为 safe，严重度为 none，证据摘要非空；摘要不包含观测轮次与观测时刻，只由名称、目标、地址、状态码与页面指纹决定。
5. CNAME 命中归属声明本身或其子域时结论为 safe；归属只按声明目标的后缀覆盖，不做字符串包含匹配。
6. CNAME 命中多个供应商后缀时取最长后缀；未匹配到供应商或供应商未启用时结论为 unknown，不给出可利用结论。
7. 供应商不可声明时结论为 safe；可声明且页面指纹包含供应商指纹时结论为 dangling，严重度 medium。
8. 可声明、地址非空且状态码为 200、页面指纹不匹配时结论为 takeover，严重度 high；地址为空或状态码为 404 时结论为 dangling。
9. 同一名称的并发观测只有一个轮次能写入证据，其余调用返回同一条结论，不得出现两个不同摘要。
10. 确认只对 dangling 与 takeover 生效，未知名称或安全结论返回 ErrNotActionable；到期时刻必须晚于当前时刻，重复确认只能延长，缩短返回 false；确认不改变结论本身，只标记压制。
11. 到期扫描移除到期归属声明与到期确认并返回处理条数；声明到期不会回头改写已经保存的历史结论，只有随后到达的新轮次按无归属重新判定。
12. 快照覆盖供应商、归属声明、结论与确认状态；恢复后结论、摘要、确认到期时刻与观测轮次保持，证据轮次不得回退；恢复空载荷或损坏结构返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一名称的证据写入与轮次比较必须原子完成（并发/原子、幂等/顺序）；归属声明与确认各有绝对到期时刻（上限/预算）；快照恢复保留全部结论与轮次（快照/恢复）。交付时给出默认占位页与陌生页面两类观测的分级对照，以及旧轮次迟到后的结论。

## 运行方式

```bash
go test ./...
```
