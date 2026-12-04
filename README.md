# batch58-go-safety-sys-12

模块路径：`gsb/batch58-go-safety-sys-12`
包名：`task`
实现文件：`bpf_program_admission.go`
用例目录：`tests/`

## 题面

一个新版本的内核程序带着超出类型预算的指令数和未授权的辅助函数被装载成功，随后同一个程序被挂到两个挂载点上；一次失败的替换还把旧程序从挂载点摘掉了。范围是 gsb/batch58-go-safety-sys-12 的 bpf_program_admission.go，包名 task，核心类型 BpfProgramAdmission，负责映射登记、程序装载准入、挂载点权限、替换与卸载。

公开接口：NewBpfProgramAdmission(cfg BpfConfig) *BpfProgramAdmission；Config() BpfConfig；RegisterMap(spec MapSpec) error；Load(req ProgramRequest) (ProgramInfo, error)；Attach(name, hook string) (AttachResult, error)；Detach(name string) error；Replace(hook, name string) (AttachResult, error)；Unload(name string) error；Program(name string) (ProgramInfo, bool)；HookPrograms(hook string) []string；Stats() AdmissionStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. RegisterMap 要求名称与类型非空、键长与值长都为正；非法返回 ErrInvalidMap，重名返回 ErrMapExists；登记只保存描述，不校验引用方。
2. Load 要求名称与类型非空，否则返回 ErrInvalidProgram；重名返回 ErrProgramExists；类型不在 TypeBudgets 中返回 ErrUnknownProgramType；指令数不为正或超过该类型预算返回 ErrInstructionBudget。
3. 每个辅助函数都必须在该类型的 AllowedHelpers 中，否则返回 ErrHelperNotAllowed；请求引用的每个映射都必须已登记，否则返回 ErrMissingMap；已装载程序数达到 MaxPrograms 返回 ErrProgramLimit。
4. 装载成功返回程序视图，包含名称、类型、指令数、去重并排序后的辅助函数与映射、装载序号；新程序默认未挂载。
5. Attach 要求程序和挂载点都非空，否则返回 ErrInvalidAttach；程序不存在返回 ErrProgramNotFound；同一程序已挂在另一个挂载点返回 ErrAlreadyAttached；同一程序重复挂到同一挂载点幂等成功，不改变顺序与配额，返回的替换来源为空。
6. 每个挂载点最多挂 MaxAttachPerHook 个程序，超过返回 ErrHookLimit 且不改变挂载点；挂载点清单按挂载顺序返回，不允许调用方修改内部切片。
7. Detach 只把程序从挂载点摘下，程序仍保持已装载；未挂载程序 Detach 返回 ErrNotAttached；Detach 后同名程序可再次挂载。
8. Unload 只能删除未挂载程序，已挂载返回 ErrAttached；不存在返回 ErrProgramNotFound；卸载后同名重新装载必须从空挂载状态和新的装载序号开始，不得继承旧挂载顺序。
9. Replace 要求挂载点恰好有一个程序，空返回 ErrHookEmpty，多于一个返回 ErrHookAmbiguous；新程序必须已装载且未挂载；成功时原位换下旧程序并保留原挂载位置，失败时旧程序必须保持挂载且挂载配额不变。
10. Snapshot 导出映射、程序、挂载点顺序与装载序号；Restore 整体替换，非法快照返回 ErrBadSnapshot 且保留原状态；恢复后挂载配额的已用数量必须与程序集合一致。
11. 所有装载、挂载、替换与卸载在同一临界区完成；同一程序并发挂到不同挂载点只能有一个成功，其余返回 ErrAlreadyAttached；挂载点读取与审计统计不得改变状态。

硬约束：并发与原子（挂载与替换互斥）；上限与预算（程序类型指令预算、已装载总数与每挂载点程序数均为硬上限）；幂等与顺序（同挂载点重复挂载不重复占位，清单按挂载顺序返回）；快照与恢复（映射、程序与挂载顺序整体保存）。

验收：交回可构建的模块与测试；全部用例通过；不得修改用例、跳过或按固定输入写死；并发挂载与替换回退自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
