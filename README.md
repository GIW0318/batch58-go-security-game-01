# batch58-go-safety-sys-10

模块路径：`gsb/batch58-go-safety-sys-10`
包名：`task`
实现文件：`module_load_guard.go`
用例目录：`tests/`

## 题面

﻿内核模块装载出现只成功一半的情况：依赖闭包中最后一项版本不匹配，但前面的模块已经进入已装载表；签名者不在白名单的模块被放行；仍被其他模块依赖的模块被卸载，随后依赖方访问到空实现。请实现 `gsb/batch58-go-safety-sys-10` 的文件 `module_load_guard.go`，包 `task`，核心类型 `ModuleLoadGuard`：一次装载请求先求解依赖闭包、做环检测与拓扑定序，再整单校验并原子装载，任何一项不通过就整单拒绝。

公开接口：
NewModuleLoadGuard(policy Policy) *ModuleLoadGuard
Policy() Policy
SetPolicy(policy Policy) error
SetKernelRelease(release string) error
KernelRelease() string
RequestLoad(req LoadRequest) (LoadResult, error)
Unload(name string) error
Loaded() []ModuleView
Module(name string) (ModuleView, bool)
Taint() bool
Stats() GateStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 策略包含是否要求签名、允许的签名者、模块允许名单、模块拒绝名单与已装载模块上限；上限非正、要求签名却没有允许签名者、名单含空项时返回 ErrInvalidPolicy。
2. SetKernelRelease 要求内核版本非空，空值返回 ErrInvalidKernel；已有模块装载时修改版本返回 ErrKernelBusy。
3. RequestLoad 要求请求非空、模块名非空、同一模块名不重复、单个模块的依赖不重复；否则返回 ErrInvalidModule 或 ErrDuplicateModule。
4. 每个待装载模块的依赖必须已经装载或在同一请求中；缺失返回 ErrMissingDependency，闭包内存在环返回 ErrDependencyCycle。
5. 待装载模块必须通过拒绝名单与允许名单检查，命中拒绝或不在允许名单返回 ErrModuleDenied；模块版本魔术与当前内核版本不一致返回 ErrVermagicMismatch。
6. 策略要求签名时，未签名或没有签名者的模块返回 ErrUnsignedModule；允许签名者非空时，签名者不在其中返回 ErrSignerNotAllowed。
7. 装载顺序由依赖闭包拓扑排序确定，同一层按模块名升序；先装载依赖再装载依赖方，返回的新装载列表按该顺序排列。
8. 整单校验通过后才修改已装载表：闭包内任一模块失败时，任何模块都不得进入已装载表，也不得增加计数；装载完成后总数超过上限返回 ErrModuleLimit，且同样不产生部分结果。
9. 已经装载的模块再次出现在请求中按已装载处理，不重复计数；它的依赖不再重复校验。
10. Unload 拒绝卸载不存在的模块与内建模块，分别返回 ErrModuleNotLoaded 与 ErrBuiltinModule；仍有已装载模块依赖它时返回 ErrHasDependents。
11. 装载未签名模块会把污点标记置位；污点标记是粘滞的，卸载模块不会清除，快照记录当时的污点状态并在恢复时带回。
12. 快照覆盖策略、内核版本、已装载模块、污点标记与请求计数；恢复前校验依赖完整且无环，恢复是整体替换。损坏载荷返回 ErrBadSnapshot 且现有已装载表不变。

硬约束：一次请求的依赖闭包整体成功或整体失败（并发/原子）；装载按依赖拓扑序执行且同层按模块名定序（幂等/顺序）；已装载模块数有上限（上限/预算）；快照整体恢复且污点不可清除（快照/恢复）。

交付时给出依赖闭包中一项失败时已装载表的前后对比、一次多模块请求的实际装载顺序，以及未签名模块装载后卸载再查询污点的结论。

## 运行方式

```bash
go test ./...
```
