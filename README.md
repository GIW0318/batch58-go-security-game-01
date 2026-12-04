# batch58-go-safety-vuln-01

模块路径：`gsb/batch58-go-safety-vuln-01`
包名：`task`
实现文件：`csp_source_arbiter.go`
用例目录：`tests/`

## 题面

页面的脚本防护被一条策略允许，却被同页另一条策略拦截；报告模式策略被当成强制策略后，正常的脚本加载被错误阻断；来源列表里同时写了 nonce 与 unsafe-inline，任意内联脚本仍被放行，攻击者可以借机注入内容。需要在模块 `gsb/batch58-go-safety-vuln-01` 的文件 `csp_source_arbiter.go` 中实现包名 `task`、核心类型 `CspSourceArbiter` 的策略裁决库：每个请求按资源类别选精确指令或回退 default-src，逐条策略裁决后取强制策略的交集，报告策略只记录违规，来源匹配覆盖 self、通配主机、scheme、nonce、hash 与 strict-dynamic。

公开接口：
NewCspSourceArbiter(cfg CspConfig) *CspSourceArbiter
Config() CspConfig
SetPolicy(policy CspPolicy) error
RemovePolicy(name string) error
Policies() []string
Evaluate(req CspRequest) (CspVerdict, error)
EffectiveDirective(policyName, resourceType string) (string, bool)
Violations() []CspViolation
ResetViolations() int
ViolationDrops() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 策略名称非空；指令只接受 default-src、script-src、style-src、img-src、connect-src、font-src、frame-src、frame-ancestors；不合法返回 ErrInvalidPolicy；策略数达到上限返回 ErrPolicyBudget；同名策略再次登记为整体替换；RemovePolicy 对未知名称返回 ErrPolicyNotFound。
2. 资源类别只接受 script、style、img、connect、font、frame、frame-ancestors；不合法返回 ErrInvalidRequest。
3. 每个策略先找资源类别对应的精确指令，缺失时才回退 default-src；frame-ancestors 不回退；两者都没有则该策略放行。
4. 来源列表按顺序匹配：none 单独出现时拒绝一切，与其他来源并存时忽略；self 只匹配与文档来源 scheme、host、port 完全一致的地址；星号只匹配 http 与 https；scheme 来源匹配同 scheme 的任意主机。
5. 主机来源支持星号前缀、显式端口与路径前缀：星号至少匹配一个子域层级且不匹配裸域；省略端口时只匹配该 scheme 的默认端口；显式端口必须相等；以斜杠结尾的路径按前缀匹配，否则按精确路径匹配。
6. nonce 来源只在 script 与 style 上生效，请求 nonce 与来源值完全一致才放行；hash 来源只在 script 与 style 上生效，请求 integrity 与来源值完全一致才放行。
7. 来源列表同时存在 nonce 或 hash 时，unsafe-inline 不生效；没有 nonce 与 hash 时，unsafe-inline 只放行内联内容，不放行外部地址。
8. script 的 strict-dynamic 只有在列表同时存在 nonce 或 hash 时生效：此时主机、scheme 与星号来源被忽略，外部脚本只在 TrustedInitiator 为真时放行，内联脚本仍按 nonce 或 hash 判定。
9. 所有强制策略独立裁决后取交集：任一强制策略拒绝则整体拒绝，阻止策略按名称字典序取第一个拒绝者；报告策略拒绝只记录违规，不影响整体允许。
10. 每条被拒绝的策略各记一条违规，记录按策略名称、资源类别与地址去重；违规记录达到上限后只累加丢弃计数，不淘汰已有记录。
11. 移除策略不清空已记录的违规；ResetViolations 清空违规记录并返回清除条数，同时把丢弃计数归零；ViolationDrops 返回累计丢弃数。
12. 快照保留全部策略、报告模式、违规记录与丢弃计数；恢复后同一请求的裁决与恢复前一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：策略按名称排序后裁决，指令回退与来源匹配顺序固定，同一请求重复裁决结果一致（确定性/顺序）；策略数量与违规记录条数各有固定上限，违规记录满后只累加丢弃计数（上限/预算）；快照保留全部策略、报告模式、违规记录与丢弃计数，恢复后裁决一致（快照/恢复）。

请提供两条策略冲突时的阻止策略、nonce 与 unsafe-inline 并存时的内联裁决，以及报告策略的违规记录与丢弃计数。

## 运行方式

```bash
go test ./...
```
