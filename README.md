# batch58-go-safety-vuln-02

模块路径：`gsb/batch58-go-safety-vuln-02`
包名：`task`
实现文件：`archive_extraction_auditor.go`
用例目录：`tests/`

## 题面

发布流水线在解包一个第三方制品时，攻击者把符号链接指向根目录之外，随后再用一个普通文件沿该链接写出目标目录；另一个制品用大小写不同的两个名字落到同一位置，覆盖了前一个文件。还有条目数或展开字节刚好压线的制品，报告只给了一个模糊的整体失败，无法知道是哪一条越界。范围是 gsb/batch58-go-safety-vuln-02 的 archive_extraction_auditor.go，核心类型为 ArchiveExtractionAuditor，负责在真正解包前审计条目落点、链接目标、重名冲突与展开预算。构造用 NewArchiveExtractionAuditor(cfg ArchiveAuditConfig)，主要接口包括 BeginPlan(planID string, entries []ArchiveEntry) (AuditReport, error)、Commit(planID string) error、Abort(planID string) error、Report(planID string) (AuditReport, bool)、PlanCount() int、CommittedCount() int、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 根目录必须是已规范化的绝对路径，否则 BeginPlan 返回 ErrInvalidRoot；计划标识不能为空，条目列表不能为空。
2. 同一计划标识重复登记相同条目时返回原报告；条目内容有任何变化返回 ErrPlanExists。条目顺序参与审计，不得重排。
3. 条目名必须是相对路径，只使用斜杠，不允许空段、点段、双点段、反斜杠、盘符前缀或前导斜杠；路径段数超过 MaxDepth 时以 depth 拒绝。反斜杠不能当作分隔符，也不能在大小写折叠后被解释成另一条路径。
4. 类型只接受 file、dir、symlink、hardlink；未知类型以 kind 拒绝，负大小以 negative_size 拒绝。接受条目的 mode 只保留 0777 范围，setuid、setgid 与 sticky 位被剥离。
5. 符号链接目标必须是相对路径且不含反斜杠或盘符；从链接所在目录解析后必须仍在根目录内，否则以 symlink_escape 拒绝。目标为空或绝对路径以 symlink_target 拒绝。
6. 符号链接按声明顺序参与解析，后续条目沿已接受的链接落到真实位置；链接成环、指向自身或链长超过 MaxLinkHops 时以 symlink_loop 或 symlink_depth 拒绝。
7. 硬链接目标必须是本计划中已经接受的普通文件；指向目录、符号链接、尚未出现的名字或计划外路径都以 hardlink_target 拒绝。硬链接不重复计入展开字节预算。
8. 两个条目解析到同一落点以 duplicate 拒绝；开启大小写折叠时，大小写不同但落点相同的条目以 case_collision 拒绝。
9. 条目数超过 MaxEntries 时整单直接 rejected，报告只含 entry_budget 拒绝项且没有接受条目；累计普通文件字节超过 MaxTotalBytes 时该条目以 size_budget 拒绝，整单不可提交，之前的接受条目仅用于诊断。
10. 提交只对待提交且没有拒绝项的计划生效，重复提交保持成功并只产生一次状态迁移；拒绝计划返回 ErrPlanRejected，已撤销计划返回 ErrPlanState，撤销只作用于待提交计划，报告与计划状态在提交后只读，外部读取拿到的是副本。
11. 快照保存计划标识、条目指纹、状态与完整报告；恢复时校验状态与拒绝项一致，坏快照返回 ErrBadSnapshot 且原计划不变。并发提交同一计划只能有一次状态迁移，所有计数与落点解析只依赖内存数据。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死；审计过程不创建真实文件，也不访问网络。交回每个条目的最终落点、拒绝原因清单以及提交前后的总字节核算。

## 运行方式

```bash
go test ./...
```
