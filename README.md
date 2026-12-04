# batch58-go-safety-net-05

模块路径：`gsb/batch58-go-safety-net-05`
包名：`task`
实现文件：`mta_sts_policy_gate.go`
用例目录：`tests/`

## 题面

邮件出口在切换下一跳中继后出现投递防护被静默降级：同一收件域的策略缓存里还留着上一份声明，有效期被按声明值放大到两天，已经过期的策略仍被用于授权；另一个收件域的通配主机模式把域本身也算了进去，强制模式下合法中继被拒绝；还有一次重复安装没有覆盖旧条目，策略计数变成两份，查询时新旧结论交替出现。请在模块 gsb/batch58-go-safety-net-05 的文件 mta_sts_policy_gate.go 中实现包名 task、核心类型 MtaStsPolicyGate 的传输安全策略缓存：安装策略、查询有效策略、按下一跳主机做投递裁决，并支持到期清理与快照恢复。

公开接口：
NewMtaStsPolicyGate(cfg GateConfig) *MtaStsPolicyGate
Config() GateConfig
SetNow(now time.Time)
InstallPolicy(req PolicyRequest) (Policy, error)
Lookup(domain string) (Policy, bool)
Authorize(domain, mxHost string) DeliveryVerdict
Expire() int
RemovePolicy(domain string) bool
PolicyCount() int
Stats() GateStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 域、模式、有效期、主机模式与策略编号必须通过校验，有效期必须为正；域与主机模式按小写并去掉末尾点归一化；模式只能是 none、testing、enforce；非 none 模式至少要有一个主机模式；任一不合法返回 ErrInvalidPolicy 且不改变缓存。
2. 单域主机模式条数超过 MaxMXPatterns 返回 ErrPatternLimit；已存在的域替换不受策略总条数限制，新增域达到 MaxPolicies 返回 ErrPolicyLimit，且不得驱逐其他域。
3. 同一域重复安装只保留一份策略；策略编号、模式、有效期与主机模式完全相同时视为幂等安装，返回原策略且不增加计数；内容不同则整体替换并以当前时刻重新计算绝对失效时刻；并发安装同一域只能留下一份策略。
4. 声明有效期超过 MaxAgeCap 时按上限截断；策略的绝对失效时刻等于安装时刻加截断后的有效期，之后不再顺延。
5. Lookup 返回策略副本，调用方修改副本不影响缓存；当前时刻到达或超过失效时刻时返回 false，不得返回过期策略。
6. 投递裁决先取有效策略：策略不存在或已到期时放行，模式按 none 记录，原因为 no-policy；none 模式即使带主机模式也只放行，不因主机不匹配而拒绝。
7. testing 模式始终放行；命中主机模式时记录匹配模式，未命中时原因为 testing-unmatched 且匹配模式为空。
8. enforce 模式只有下一跳主机被某个主机模式覆盖才放行；精确模式要求主机完全相等，通配模式只覆盖其下级名称，不覆盖通配符左侧为空的那个域本身。
9. 主机名比较前按小写并去掉末尾点归一化；空主机或含空白的下一跳一律拒绝，原因为 invalid-mx。
10. Expire 移除所有已到失效时刻的策略并返回条数，重复调用返回 0；到期清理后同一域可重新安装，旧策略不得复活。
11. RemovePolicy 按归一化域删除并返回是否存在，重复删除返回 false；删除不影响其他域。
12. 快照覆盖策略、绝对失效时刻与计数，恢复为整体替换；损坏载荷返回 ErrBadSnapshot 且现有缓存不变；所有时间只来自 SetNow，不读系统时钟。

必须同时满足：同一域安装与替换原子完成，并发安装后只保留一份策略（并发/原子）；策略总条数与单域主机模式条数各有上限（上限/预算）；快照按绝对失效时刻整体恢复，过期策略不得复活（快照/恢复）。把两次安装的策略编号与失效时刻、enforce 命中与未命中的裁决原因一并交回；域与主机模式都不许写死，测试文件保持原样。

## 运行方式

```bash
go test ./...
```
