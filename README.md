# batch58-go-safety-auth-09

模块路径：`gsb/batch58-go-safety-auth-09`
包名：`task`
实现文件：`resource_audience_binder.go`
用例目录：`tests/`

## 题面

同一资源在授权端出现两个受众：一个请求写 https://api.example:443/orders，另一个写 https://API.EXAMPLE/orders，系统把它们当成两个不同受众，为其中一个签发的令牌在另一个资源上被拒绝；更严重的是，为资源甲签发的令牌被拿到资源乙使用也被接受。排查发现资源地址的大小写、默认端口和空查询串写法不统一，登记、签发与核对各自做了一套比较。范围是 gsb/batch58-go-safety-auth-09 的 resource_audience_binder.go，核心类型是 ResourceAudienceBinder，负责资源指示符规范化、受众绑定授权、使用核对、收窄轮换与撤回级联。公开接口如下：

NewResourceAudienceBinder(cfg BinderConfig) *ResourceAudienceBinder
Config() BinderConfig
SetNow(now time.Time)
RegisterResource(indicator, audience string) (Resource, error)
ResourceFor(indicator string) (Resource, bool)
IssueGrant(grantID, subject, clientID string, indicators []string, ttl time.Duration) (AudienceGrant, error)
VerifyUse(grantID, indicator string) (UseDecision, error)
RotateGrant(grantID string, indicators []string) (AudienceGrant, error)
RevokeGrant(grantID string) error
RevokeResource(indicator string) int
GrantFor(grantID string) (AudienceGrant, bool)
ResourceCount() int
SweepExpired() int
Stats() BinderStats
Snapshot() ([]byte, error)
Restore(data []byte) error

BinderConfig 含 MaxResourcesPerGrant、MaxGrantTTL、DefaultGrantTTL；Resource 含 Indicator、Canonical、Audience、Active；AudienceGrant 含 GrantID、Subject、ClientID、Audience、Version、IssuedAt、ExpiresAt、Revoked；UseDecision 含 GrantID、Subject、ClientID、Resource、Audience、VerifiedAt；BinderStats 含 GrantsIssued、Verifications、Allowed、Denied、ResourceRevocations、GrantsSwept。

行为与边界：
1. 资源指示符只接受 https 绝对地址，拒绝用户信息、片段、点段路径和空主机，否则 ErrBadIndicator；主机小写、默认端口 443 去掉、空路径补成斜杠，其他端口保留；查询串按原字节比较，?a=1 与 ?a=1& 视为不同资源。
2. RegisterResource 按规范形式幂等：同一规范地址重复登记返回第一次的记录，不新增条目，也不改写受众名称。
3. 撤回后的规范地址成为永久墓碑，再次登记同一地址返回 ErrResourceRevoked。
4. IssueGrant 要求授权号、主体、调用方非空且资源列表非空，否则 ErrInvalidRequest；每个指示符都要已登记且未撤回，分别返回 ErrUnknownResource 与 ErrResourceRevoked。
5. 同一授权内的重复指示符按首次出现去重；去重后数量超过 MaxResourcesPerGrant 返回 ErrResourceBudget；授权号重复返回 ErrGrantExists。
6. 有效期为负或超过 MaxGrantTTL 返回 ErrGrantTTL，等于零时使用 DefaultGrantTTL；签发时刻取当前逻辑时钟，到期时刻等于签发时刻加有效期。
7. VerifyUse 依次判定：授权不存在、已撤销、已到期、指示符不合法、指示符不在受众内、资源已撤回，分别返回 ErrGrantNotFound、ErrGrantRevoked、ErrGrantExpired、ErrBadIndicator、ErrAudienceMismatch、ErrResourceRevoked；到达到期时刻即视为过期。
8. 核对成功返回规范资源、受众名称、主体、调用方和核对时刻，并累加统计。
9. RotateGrant 只允许从现有受众中取子集，结果按输入顺序保存并令 Version 加一；出现当前受众以外的资源返回 ErrAudienceWiden。
10. 轮换到与当前集合相同且顺序无关的受众是幂等的，不增加 Version；已撤销或已过期的授权不能轮换，分别返回 ErrGrantRevoked 与 ErrGrantExpired。
11. RevokeGrant 幂等；RevokeResource 按规范地址撤回并把所有包含它的未撤销授权计入返回数量，重复撤回返回零，之后为它签发新授权返回 ErrResourceRevoked。
12. 快照保留资源、授权、撤回墓碑与统计；SweepExpired 删除已过期授权并返回数量；Stats 累计签发、核对、放行、拒绝与撤回；Restore 遇到损坏内容、版本不符或重复规范地址返回 ErrBadSnapshot，且保持原状态不变。

硬约束：同一授权号的并发签发只能成功一次；受众轮换只能收窄，不能扩大；每个授权的资源数与有效期都有上限；快照必须保留撤回墓碑。撤回与核对交错时，核对结果必须能看到最新的撤回状态。并发登记、签发与撤回需互斥。

验收：交回 resource_audience_binder.go 的实现与说明，保证既有验证程序全部通过，不得修改、跳过或按固定输入写死；只做本地实现，只依赖标准库。

## 运行方式

```bash
go test ./...
```
