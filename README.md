# batch58-go-safety-sys-05

模块路径：`gsb/batch58-go-safety-sys-05`
包名：`task`
实现文件：`landlock_rule_composer.go`
用例目录：`tests/`

## 题面

某隔离域在叠加第二层限制后仍能读取只该由父域开放的目录：子域把父域未声明的写权限写进自己的规则，封印后按自身声明直接放行；路径规则按字符串前缀比较，/srv/data 的授权被错误扩展到 /srv/database；另一个域在封印后追加规则，同一路径出现两套生效结论。请在模块 gsb/batch58-go-safety-sys-05 的文件 landlock_rule_composer.go 中实现包名 task、核心类型 LandlockRuleComposer 的访问规则组合器：草案阶段收集路径规则与处理位，封印后计算逐路径生效权限。

公开接口：
NewLandlockRuleComposer(cfg ComposerConfig) *LandlockRuleComposer
Config() ComposerConfig
CreateDomain(parentID int, name string) (int, error)
SetHandled(domainID int, rights AccessRights) error
AddPathRule(domainID int, path string, rights AccessRights) error
RemovePathRule(domainID int, path string) bool
Enforce(domainID int) error
Effective(domainID int, path string) AccessRights
Allowed(domainID int, path string, requested AccessRights) bool
DomainInfo(domainID int) (DomainInfo, bool)
DomainCount() int
Stats() ComposerStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 构造时按接口版本建立名称为 root 的根域，根域处于草案态且处理位默认为该版本支持的全部权限；域编号从 0 连续分配，根域父编号为 -1；域数量与单域规则数量受配置上限约束。
2. 创建子域只能挂在已封印父域下，先校验父域存在与状态，再校验名称与数量上限；父域不存在返回 ErrUnknownDomain，父域仍是草案返回 ErrParentNotEnforced，名称空白返回 ErrInvalidDomain，超出域上限返回 ErrDomainLimit；新建子域处于草案态。
3. SetHandled 只能在草案域调用，封印域返回 ErrDomainSealed；处理位必须是被接口版本支持的集合；子域处理位不得超出父域处理位，否则 ErrNarrowingViolation。
4. 接口版本决定可用权限：低版本不得接受高版本才出现的权限，设置处理位或添加规则时遇到不支持权限返回 ErrRightUnsupported。
5. AddPathRule 只接受绝对路径，空路径、相对路径或带首尾空白的路径返回 ErrInvalidPath；规则权限必须非零且完全落在处理位内，否则 ErrRuleOutsideHandled。
6. 同一路径重复添加按后者替换，规则数不增加；单域规则数达到上限后新路径返回 ErrRuleLimit，已存在路径的替换不受上限影响。
7. RemovePathRule 只在草案域生效，按绝对路径精确删除，删除成功返回 true，重复删除或封印后调用返回 false。
8. Enforce 把草案域置为已封印并冻结规则与处理位；重复封印返回 ErrDomainSealed，封印后任何规则增删都返回 ErrDomainSealed。
9. 生效权限只对已封印域计算：先取覆盖该路径的最长匹配规则的权限，再与处理位求交，再与父域在同一路径上的生效权限求交；草案域与未知域返回零权限。
10. 路径覆盖按路径段边界判断，/srv/data 覆盖 /srv/data 及其下级，但不覆盖 /srv/database 这类同前缀兄弟。
11. Allowed 只在请求权限全部包含于生效权限时为 true，请求零权限视为通过；每次裁决计入统计，Stats 返回域数、已封印域数、规则数与允许、拒绝次数。
12. 快照保存域名称、父子关系、处理位、规则、封印状态与计数，恢复为整体替换；损坏载荷返回 ErrBadSnapshot 且现有状态不变。

约束如下：规则增删、处理位调整与封印在同一原子步骤内完成（并发/原子）；子域只能收窄父域，任何一步都不得放宽（只收窄/单调）；域与规则数量各有上限（上限/预算）；快照恢复保持封印状态与父子关系（快照/恢复）。最终需要的是根域与子域在同一路径的权限对照、路径段边界结论和封印后修改被拒的结果；实现只在本地完成，测试文件不动。

## 运行方式

```bash
go test ./...
```
