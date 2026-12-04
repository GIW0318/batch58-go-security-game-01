# batch58-go-safety-sys-07

模块路径：`gsb/batch58-go-safety-sys-07`
包名：`task`
实现文件：`kernel_module_load_guard.go`
用例目录：`tests/`

## 题面

一台主机在一次内核更新后出现两类异常：依赖加速模块的上层模块加载失败，随后业务进程访问到未解析的符号而退出；回看装载记录，上一次装载在依赖缺失时仍然落地了前几个模块，而被强制装载的模块也没有把污染状态传给依赖它的模块。请在一个独立模块 gsb/batch58-go-safety-sys-07 的文件 kernel_module_load_guard.go 中，以包名 task、核心类型 KernelModuleLoadGuard 实现内核模块装载与卸载的记录器：一次装载作为一个整体校验签名、魔数与依赖，按依赖顺序落地，卸载时守住引用计数与下游依赖者。

公开接口：NewKernelModuleLoadGuard(cfg ModuleGuardConfig) *KernelModuleLoadGuard；Config() ModuleGuardConfig；LoadBatch(specs []ModuleSpec) (LoadReport, error)；Unload(name string) error；Acquire(name string) error；Release(name string) error；Status(name string) (ModuleState, bool)；LoadedNames() []string；Dependents(name string) []string；TaintedNames() []string；Generation() int；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 模块名、版本、签名者与依赖列表都参与校验；名字为空、版本为零、依赖条数超过单模块上限或依赖名为空返回 ErrInvalidSpec，本次装载不改变任何状态。
2. 本次装载集合内不允许重名；模块已处于已装载状态返回 ErrAlreadyLoaded；只要有一个模块不满足，整次装载拒绝，不留下部分结果；本次装载后模块总数超过上限返回 ErrModuleBudget。
3. 签名者不在可信集合时返回 ErrUntrustedSigner；强制装载可以绕过签名信任，但仍然要记录污染与原因。
4. 版本魔数与配置要求不符返回 ErrMagicMismatch；强制装载也不能越过魔数校验，整次装载仍然拒绝。
5. 依赖只能指向本次集合内的模块或已装载模块；缺失依赖返回 ErrDependencyMissing，依赖图出现环返回 ErrDependencyCycle，两类错误都不落地任何模块。
6. 装载顺序由依赖图决定，依赖先于依赖者；同一层可同时装载的模块按模块名升序排列，返回的装载顺序与声明顺序无关；每次成功装载把装载代次加一。
7. 装载成功后模块状态为已装载，引用计数从零开始；污染模块的全部下游依赖者都带污染标记，污染原因可读。
8. 引用计数只能通过 Acquire 增加、通过 Release 减少；计数为零时 Release 返回 ErrRefUnderflow；卸载要求计数为零且没有已装载的下游依赖者，否则返回 ErrInUse。
9. 卸载成功返回 nil 并把模块移出已装载集合；未装载模块的 Acquire、Release、Unload 都返回 ErrNotLoaded。
10. LoadedNames 返回升序副本；Dependents 返回直接依赖该模块的已装载模块名升序副本；TaintedNames 返回带污染标记的已装载模块名升序副本。
11. 快照保存已装载模块、污染记录、引用计数、装载代次与拒绝计数；恢复是整体替换，恢复后继续装载与卸载的结论与快照时一致。
12. 快照损坏返回 ErrBadSnapshot 且现有记录保持不变；并发装载同一模块只有一个成功，其余得到已装载结论。

硬约束：一次装载的校验与落地是原子的，任何校验失败都不得留下部分模块；装载顺序由依赖图确定，同层按模块名升序，重复执行得到相同顺序；模块总数、单模块依赖条数与可信签名者集合共同约束每次装载；污染标记随依赖边单向传播，并在模块卸载之后继续保留。交付时给出一次依赖缺失装载前后的已装载集合，以及强制装载后基础模块与依赖者各自的污染标记。

## 运行方式

```bash
go test ./...
```
