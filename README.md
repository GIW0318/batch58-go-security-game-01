# batch58-go-safety-vuln-04

模块路径：`gsb/batch58-go-safety-vuln-04`
包名：`task`
实现文件：`rule_pack_migrator.go`
用例目录：`tests/`

## 题面

规则包从上一版升到下一版后，多个漏洞检测结论仍挂在旧规则标识上：新包不再产出这些标识，审计汇总却把它们算进活跃风险；同一个指纹在两条旧规则下各有一条结论，合并后没有去重；退役规则的豁免还在继续压制新结论。范围是 gsb/batch58-go-safety-vuln-04 的 rule_pack_migrator.go，包名 task，核心类型 RulePackMigrator，负责带版本的规则目录、检测结论与豁免的整体迁移。

公开接口：
NewRulePackMigrator(cfg MigratorConfig) *RulePackMigrator
Config() MigratorConfig
SetNow(now time.Time)
RegisterRule(rule RuleRecord) error
AddFinding(f Finding) error
AddWaiver(w Waiver) error
LookupFinding(ruleID, fingerprint string) (Finding, bool)
Apply(plan MigrationPlan) (MigrationResult, error)
CurrentVersion() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 规则标识非空、严重度只接受四个档位、注册版本等于当前版本，否则返回 ErrInvalidRule；重复注册返回 ErrRuleExists。
2. 结论以规则标识与指纹组成唯一键，规则不存在返回 ErrUnknownRule，同键重复返回 ErrFindingExists，结论严重度承袭规则。
3. 豁免必须对应已存在的结论，到期时刻必须晚于当前时刻，否则返回 ErrWaiverExpired；同键重复返回 ErrWaiverExists。
4. 迁移只接受从当前版本到当前版本加一，回放、跳跃或倒退都返回 ErrPackVersion，并且不改变任何状态。
5. 当前版本的每条规则必须在映射里恰好出现一次，缺项返回 ErrPlanIncomplete，未知旧规则或重复旧规则返回 ErrMappingInvalid。
6. 映射分为改名、合并、扇出与退役；前三类必须给出一到多个新规则，退役必须不给新规则；新标识不得与目录中任何标识相同，单个旧规则的后继数不得超过配置上限，否则返回 ErrMappingInvalid。
7. 迁移先做全量校验再一次性提交；任何一条映射非法时，版本、目录、结论与豁免都保持原样。
8. 改名把结论与豁免整体迁到新标识；合并把多个旧规则下同指纹的结论去重成一条，并采用新规则的严重度；扇出把一条结论复制到每个新规则。
9. 退役把结论置为已关闭并写入退役原因，同时作废其豁免；已关闭的结论在后续迁移中保持关闭，不被重新打开。
10. 迁移时已到期的豁免直接作废并计入作废数，不随规则继续生效；合并产生的重复豁免只保留到期更早的一条。
11. 快照覆盖版本、目录、结论与豁免；恢复是整体替换，损坏载荷返回 ErrBadSnapshot 且现有内容保持不变。
12. 同一时刻的重复查询结果一致；所有时间只来自 SetNow，不读系统时钟。

硬约束：迁移校验与提交必须原子，并发提交同一迁移只有一次生效（并发/原子）；同一计划重复提交返回版本错误，版本只前进一格（幂等/顺序）；结论与豁免规模受后继上限与迁移条目上限约束（上限/预算）；快照恢复整体替换并保留关闭状态（快照/恢复）。

交付时给出换版前后的规则标识对照、结论与豁免的迁入迁出计数，以及同一指纹在合并前后的条数对比。验收以换版规则标识、豁免迁入迁出计数与同一指纹条数对比为准。

## 运行方式

```bash
go test ./...
```
