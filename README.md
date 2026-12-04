# batch58-go-safety-sys-04

模块路径：`gsb/batch58-go-safety-sys-04`
包名：`task`
实现文件：`module_load_gate.go`
用例目录：`tests/`

## 题面

一台主机在启用完整性锁定模式后，未签名模块仍能装载，因为装载路径只记录了拒绝次数却没有真正拦住；管理员把锁定模式从机密性改回普通，系统也接受了；同一模块在锁定收紧后再次装载，引用计数照样增加，签名却没有重新核对；卸载最后一个引用后，之前的未签名装载记录也被清掉，审计里看不到污点。请在模块 `gsb/batch58-go-safety-sys-04` 的文件 `module_load_gate.go` 中实现包名 `task`、核心类型 `ModuleLoadGate` 的模块装载门禁：按签名状态与锁定模式裁决装载，并把不可逆的污点标记保留下来。

公开方法签名：
NewModuleLoadGate(cfg GateConfig) *ModuleLoadGate
Config() GateConfig
SetLockdown(mode string) error
Lockdown() string
AllowDigest(digest string) error
IsAllowed(digest string) bool
Load(req ModuleRequest) (LoadVerdict, error)
Unload(name string) (ModuleState, error)
Lookup(name string) (ModuleState, bool)
ModuleCount() int
LoadedNames() []string
TaintFlags() []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 装载上限至少为一，白名单上限不得为负；锁定模式只能取 none、integrity、confidentiality；配置不满足时公开方法返回 ErrInvalidConfig。
2. SetLockdown 只允许按 none、integrity、confidentiality 的顺序收紧；同一模式重复设置成功且不改变状态，反向设置返回 ErrLockdownRegress，未知模式返回 ErrInvalidMode；收紧不会卸载或隔离已经装载的模块，也不改变其引用计数。
3. Load 要求模块名与摘要非空白、签名状态只能取 valid、invalid、absent、untrusted，否则返回 ErrInvalidModule；坏签名返回 ErrBadSignature 且不留下任何污点。
4. 签名状态为 valid 时任何模式都允许装载；absent 只在 none 模式允许，在 integrity 模式还要求摘要已进白名单，在 confidentiality 模式一律返回 ErrUnsignedRejected；untrusted 只在 none 模式允许，其余模式返回 ErrUntrustedRejected。
5. 允许装载的 absent 与 untrusted 分别写入 unsigned 与 untrusted_key 污点；污点按字典序返回且只增不减，卸载模块不会清除污点。
6. 已装载模块重复装载时只比较摘要并增加引用计数，不再校验签名；摘要不同返回 ErrModuleConflict；装载上限只限制不同模块的数量，达到上限后重复装载仍可增加引用计数，全新模块返回 ErrModuleLimit。
7. Unload 每次减少一个引用，减到零时把模块移出装载表并返回引用计数为零的记录；未知模块或空白名称返回 ErrNotLoaded 或 ErrInvalidModule；同一模块重复卸载到零之后再次卸载返回 ErrNotLoaded。
8. AllowDigest 要求摘要非空白，重复登记返回 ErrDigestExists，达到白名单上限返回 ErrAllowlistLimit；白名单一旦加入不能删除；IsAllowed 只查询白名单，不改变任何状态。
9. LoadedNames 按字典序返回已装载模块名；TaintFlags 按字典序返回污点；ModuleCount 只统计不同模块，不统计引用计数。
10. 并发装载同一模块只能产生一条装载记录，最终引用计数等于成功装载次数；并发下污点标记最多出现一次。
11. 快照覆盖锁定模式、已装载模块与引用计数、污点标记与白名单；恢复后锁定模式不能因此放宽，装载、卸载、白名单查询与污染结果必须与恢复前一致；损坏载荷返回 ErrBadSnapshot 且现有状态不变。
12. 白名单只对 absent 生效，坏签名与 untrusted 即使摘要已进白名单也按原规则拒绝；所有判断都基于请求中的签名状态与摘要，不读取外部文件或系统时钟。

硬约束：锁定模式只收紧不放宽（单调/不可逆）；装载模块数与白名单数都有硬上限（上限/预算）；并发装载只产生一条记录且引用计数准确（并发/原子）；快照整体恢复且损坏时不改动现有状态（快照/恢复）。交付时给出三种锁定模式下同一组模块的装载结论、污点标记与引用计数，并指出哪一次重复装载只增加了计数而没有重新核对签名。

## 运行方式

```bash
go test ./...
```
