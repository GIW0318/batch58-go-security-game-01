# batch58-go-safety-sys-11

模块路径：`gsb/batch58-go-safety-sys-11`
包名：`task`
实现文件：`cgroup_delegation_guard.go`
用例目录：`tests/`

## 题面

运维子系统接管一个控制组子树后，子组里出现了父组从未启用的 io 控制器；撤销委派之后，旧委派方仍能向该子树迁移进程，而重新接管时组视图又显示为未撤销。范围是 gsb/batch58-go-safety-sys-11 的 cgroup_delegation_guard.go，包名 task，核心类型 CgroupDelegationGuard，负责控制组树的建立与删除、控制器继承、进程归属、委派权限以及审计视图与快照恢复。

公开接口：NewCgroupDelegationGuard(cfg GuardConfig) *CgroupDelegationGuard；Config() GuardConfig；CreateGroup(path, parent string) error；RemoveGroup(path string) error；EnableControllers(path string, controllers []string) error；ControllerSet(path string) ([]string, error)；MigrateProcess(pid int, path string) error；ProcessCount(path string) int；Delegate(path, holder string) (DelegationLease, error)；RevokeDelegation(path string) int；GroupInfo(path string) (GroupInfo, bool)；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 根组 / 由构造时建立且不可删除；CreateGroup(path, parent) 只能创建 parent 的直接子组，path 必须是 parent 加一段非空名字；父组不存在返回 ErrGroupNotFound，组已存在返回 ErrGroupExists，path 形式不对返回 ErrInvalidPath。
2. 每个组最多有 MaxChildrenPerGroup 个直接子组，创建超过上限返回 ErrChildLimit 且不产生新组；组还有子组或有进程时 RemoveGroup 返回 ErrGroupNotEmpty；根组删除返回 ErrRootGroup。
3. EnableControllers 只接受配置里的控制器名；空列表返回 ErrNoControllers，未知名返回 ErrUnknownController；非根组请求的每个控制器都必须已在父组启用，否则返回 ErrControllerUnavailable；重复启用同一个控制器成功且集合不重复，ControllerSet 按字典序返回。
4. Delegate 返回包含租约标识、根路径、持有人、深度和代际的租约；未委派组首次委派代际为 1，深度按最近的委派祖先累加，超过 MaxDelegationDepth 返回 ErrDepthLimit；同一组重复委派返回 ErrAlreadyDelegated；持有人为空返回 ErrInvalidHolder。
5. RevokeDelegation 把该组及其所有已委派后代一起置为已撤销，返回本次撤销的租约数；重复撤销返回 0；撤销后的子树不能建子组、不能开控制器、不能迁入进程，统一返回 ErrDelegationRevoked。
6. 撤销后重新委派必须以更高代际重新开始，旧代际租约不得复活；带委派标记的组直接删除返回 ErrGroupDelegated。
7. MigrateProcess 要求进程号为正，否则 ErrInvalidProcess；目标组不存在返回 ErrGroupNotFound；同一进程已在该组时重复迁移成功且计数不变；迁移成功后原组计数减一、目标组计数加一。
8. ProcessCount 对不存在的组返回 -1；GroupInfo 对不存在的组返回 false；两者返回的控制器集合都不允许调用方修改内部状态。
9. Snapshot 导出组树、每组的控制器、进程归属、委派持有人、深度、代际与撤销标记；Restore 必须整体替换；输入不是合法快照（含 nil、空字节或结构缺失）返回 ErrBadSnapshot 且保留原状态；恢复后已撤销子树仍保持冻结。
10. 所有改变树或进程归属的操作必须在同一临界区完成；同一进程的并发迁移只能落在一个组，组计数与快照必须一致。
11. 相同输入的重复操作要幂等：重复启用控制器、同组重复迁移、重复撤销都不得改变计数或返回非预期错误。

硬约束：并发与原子（迁移和视图读取互斥）；快照与恢复（整体替换且失败不改状态）；上限与预算（每组子组数和委派深度为硬上限）；幂等与顺序（重复操作不重复计数，控制器集合按字典序稳定）。

验收：交回可构建的模块与测试；全部用例通过；不得修改用例、跳过或按固定输入写死；并发迁移和快照恢复自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
