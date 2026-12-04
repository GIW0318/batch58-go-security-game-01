# batch58-go-safety-sys-09

模块路径：`gsb/batch58-go-safety-sys-09`
包名：`task`
实现文件：`pam_policy_evaluator.go`
用例目录：`tests/`

## 题面

同样的登录名，在不同服务上表现相反：有的服务在 sufficient 成功后仍继续执行后面的拒绝行，有的服务在 required 已经失败后又被 sufficient 成功翻成放行；把 include 和 substack 混用时，父栈还会提前结束。这些问题在同一个服务上叠加时，登录结果会随栈行顺序和结果列表的排列而变化，排查时很难复现。服务配置由多个团队分别维护，行数不多但组合复杂。范围是 gsb/batch58-go-safety-sys-09 的 pam_policy_evaluator.go，核心类型是 PamPolicyEvaluator，负责服务栈与子栈加载、按类型求值、控制语义裁定与步骤解释。公开接口如下：

NewPamPolicyEvaluator(cfg PamConfig) *PamPolicyEvaluator
Config() PamConfig
LoadService(service string, lines []StackLine) error
LoadSubstack(name string, lines []StackLine) error
RemoveService(service string) error
Evaluate(service, stackType string, results []ModuleResult) (StackVerdict, error)
Explain(service, stackType string, results []ModuleResult) ([]Step, error)
Services() int
Substacks() int
Validate(service string) error
Stats() PamStats
Snapshot() ([]byte, error)
Restore(data []byte) error

PamConfig 含 MaxIncludeDepth、MaxStackLines；StackLine 含 Type、Control、Module；ModuleResult 含 Module、Outcome；Step 含 Index、Stack、Depth、Control、Module、Outcome、Effect；StackVerdict 含 Allowed、DecidedBy、Reason、Steps；PamStats 含 StackLoads、Evaluations、Allows、Denials。

行为与边界：
1. Type 只接受 auth、account、password、session，Control 只接受 required、requisite、sufficient、optional、include、substack，Module 去空白后不得为空，否则 ErrInvalidStack；单栈行数超过 MaxStackLines 返回 ErrStackTooLarge。
2. LoadService 与 LoadSubstack 都是整体替换；替换后旧行不再参与求值；Services 与 Substacks 只统计当前已加载的条目。
3. RemoveService 删除服务并返回 nil，缺失服务返回 ErrServiceNotFound；未知服务求值同样返回 ErrServiceNotFound。
4. Evaluate 只处理与 stackType 相同的行；该类型没有任何行返回 ErrEmptyStack；stackType 非法返回 ErrInvalidStack。
5. 结果列表按模块名索引，模块名重复、Outcome 不是 success、failure、ignore 或模块名为空都返回 ErrBadResult；栈中模块没有结果时按失败处理。
6. required 失败累计为最终拒绝；requisite 失败立即拒绝并停止后续行；两者成功都不额外加分。Reason 固定为 required-failed、requisite-failed、sufficient-success、optional-success、default-deny，DecidedBy 取触发该结论的模块。
7. sufficient 成功且此前没有 required 失败时立即放行；此前已有 required 失败时忽略该成功并继续；sufficient 失败不改变结论。
8. optional 成功只作为最后兜底，optional 失败或缺失都被忽略；既有 required 失败时 optional 成功不能翻案。
9. 只有 optional 成功的栈最终放行，全部 optional 都失败的栈最终按默认拒绝处理。
10. include 按插入处理：子栈提前终止时终止父栈，子栈正常结束时的 required 失败并入父栈；substack 把子栈结果封装成一条 required 记录，子栈提前终止不外传。
11. include 与 substack 引用缺失栈返回 ErrStackNotFound，成环返回 ErrIncludeCycle，嵌套深度超过 MaxIncludeDepth 返回 ErrIncludeDepth；同一引用图重复求值必须给出相同结果。
12. 快照必须包含服务栈、子栈与统计，恢复后引用图仍可解析；Validate 只校验引用图不执行求值；Restore 遇到损坏内容、版本不符或超限行数返回 ErrBadSnapshot，且保持原状态不变。

硬约束：行序就是求值顺序，不允许按模块名重排；引用深度有上限并做环检测；服务加载是整体替换，不能出现半新半旧；快照必须覆盖引用图。同一份栈与同一份结果重复求值必须逐行一致，不能受遍历顺序影响；加载失败不能覆盖旧栈；求值过程中出现的引用错误要在返回前暴露，不能静默按失败处理。并发加载与求值需要互斥。

验收：交回 pam_policy_evaluator.go 的实现与说明，保证既有验证程序全部通过，不得修改、跳过或按固定输入写死；只做本地实现，只依赖标准库。并说明控制语义、引用图和快照恢复的判定依据。

## 运行方式

```bash
go test ./...
```
