# batch58-go-safety-vuln-05

模块路径：`gsb/batch58-go-safety-vuln-05`
包名：`task`
实现文件：`workflow_pin_auditor.go`
用例目录：`tests/`

## 题面

构建流水线在外部动作引用仍是浮动引用时继续产出制品，审计报告只记录了引用文本，没有区分提交摘要与可变引用；敏感触发器上的写权限被普通引用问题掩盖，放行结论仍然生成；策略修订后旧报告继续复用，按新规则应拦截的工作流没有被重新评定。请在模块 gsb/batch58-go-safety-vuln-05 的文件 workflow_pin_auditor.go 中实现包名 task、核心类型 WorkflowPinAuditor 的引用固定审计器：对有序步骤分类引用、按策略产出稳定发现项，并支持限期豁免与报告缓存。

公开接口：
NewWorkflowPinAuditor(policy AuditPolicy) *WorkflowPinAuditor
Policy() AuditPolicy
SetPolicy(policy AuditPolicy) error
SetNow(now time.Time)
Audit(wf WorkflowSpec) (AuditReport, error)
Report(workflowID string) (AuditReport, bool)
Waive(workflowID, fingerprint, reason string, ttl time.Duration) error
Waivers(workflowID string) []Waiver
WorkflowCount() int
Stats() AuditorStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 工作流标识、触发器、至少一个任务与非空步骤必须存在；步骤的引用与执行命令不能同时为空，否则 ErrInvalidWorkflow 且不生成报告。
2. 引用分类：以 ./ 开头为本地路径，docker:// 开头为容器镜像，其余按 owner/repo@ref 拆分；ref 为四十位小写十六进制视为提交摘要，否则视为可变引用或分支；容器镜像按外部引用处理，不能因为没有 owner/repo 形式就跳过固定判定。
3. 要求提交摘要时，外部动作引用不是提交摘要产生 unpinned-action 高危发现项；本地动作不参与固定判定，是否允许由策略决定。
4. 引用不是提交摘要且 owner 不在可信发布者集合时产生 untrusted-source 高危发现项；已固定到提交摘要的引用不再产生该发现项。
5. 每个步骤最多产生一条固定类发现项，按固定规则与发布者规则的先后只取首个命中，不得对同一步骤重复累计。
6. 敏感触发器在敏感集合内且权限表存在任一 write 值时产生 sensitive-trigger-write 高危发现项；只有 read 权限不产生。
7. 本地动作在策略不允许时产生 local-action 中危发现项，允许时不产生任何固定类发现项；可复用工作流引用只检查其 at 引用是否固定，不展开被调用工作流内部步骤。
8. 发现项按步骤下标、代码、目标排序；发现项保存原始引用文本与步骤下标；同一工作流同一输入重复审计返回相同摘要、相同顺序与相同指纹，缓存命中不增加审计计数；Report 按工作流返回最近报告，未审计返回 false。
9. 单工作流发现项数量受 MaxFindings 限制；超过时保留前若干条并追加 findings-truncated 标记，标记本身计入上限。
10. 豁免绑定发现项指纹与绝对到期，理由为空或有效期不为正返回 ErrInvalidWaiver；登记后报告中的对应发现项标记为已豁免，到期后重新审计不再豁免，过期豁免不出现在查询结果中。
11. 策略修订必须非空且与当前修订不同，否则 ErrInvalidPolicy；修订变化后旧报告全部不可见，必须重新审计。
12. 快照保存策略、报告、豁免与计数，恢复整体替换；损坏载荷返回 ErrBadSnapshot 且现有状态不变；所有时间只来自 SetNow。

不可妥协的约束：同一输入重复审计必须幂等并保持发现项顺序与指纹稳定（幂等/顺序）；单工作流发现项数量与报告缓存条目受上限约束（上限/预算）；策略、报告与豁免按绝对到期整体恢复（快照/恢复）；审计与豁免登记在同一原子步骤内完成（并发/原子）。请用连续两次审计的指纹序列、豁免到期前后的报告差异、策略修订后旧报告不可见的证据来说明结论；输入不得写死，测试保持原样。

## 运行方式

```bash
go test ./...
```
