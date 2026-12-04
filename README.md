# batch58-go-safety-sys-02

模块路径：`gsb/batch58-go-safety-sys-02`
包名：`task`
实现文件：`landlock_ruleset_guard.go`
用例目录：`tests/`

## 题面

一台多租户执行节点的文件访问规则在两次下发后出现越权：第一版只允许读取服务目录，第二版却被写成同时允许写入和执行，而沙箱进程在下一次检查时拿到了写入权限；另一些路径在父子规则同时存在时，检查结果与最深目录的预期不一致，同一路径在父规则与子规则同时存在时，系统应当只认最深的一条，而不是把两条权限合并。范围是 gsb/batch58-go-safety-sys-02 的 landlock_ruleset_guard.go，核心类型为 LandlockRulesetGuard，负责分层规则集的草稿、提交、回退、路径规则求值与权限掩码交集。构造用 NewLandlockRulesetGuard(cfg LandlockConfig)，主要接口包括 AddLayer(layerID string, handled AccessMask) (RulesetLayer, error)、AddPathRule(layerID, path string, access AccessMask) error、CommitLayer(layerID string) (RulesetLayer, error)、AbortLayer(layerID string) error、EffectiveMask() AccessMask、Allowed(path string) AccessMask、Check(path string, requested AccessMask) error、RemoveLastLayer() (RulesetLayer, bool)、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 层标识不能为空，同一标识不能同时存在于草稿或已提交栈；已提交层数达到 MaxLayers 后 AddLayer 返回 ErrLayerLimit。
2. handled 掩码必须非零且只含已定义权限位。ABI 小于 1 返回 ErrUnsupportedABI；ABI 小于 2 时包含 AccessMakeDir 的层同样返回 ErrUnsupportedABI。未定义位一律视为非法，不能靠截断掩码绕过检查。
3. 路径规则必须是绝对路径、已规范化，不允许点段、双斜杠和尾斜杠歧义；根路径允许。同一层内同一路径只能有一条规则，重复返回 ErrDuplicateRule。
4. 规则权限必须非零且是所属层 handled 的子集，否则返回 ErrInvalidAccess；只有草稿层可以加规则，已提交层返回 ErrLayerNotDraft。
5. 提交要求草稿至少有一条路径规则，且 handled 是当前有效掩码的子集；任何放宽都返回 ErrWidenForbidden。提交是原子的：失败时已生效栈不变，草稿保留，修正后可再次提交。
6. 有效掩码等于基座掩码与全部已提交层 handled 的交集；Allowed 在每一层内按最深前缀规则取值，没有匹配规则时该层拒绝。根路径规则不能穿透后续没有任何匹配规则的层。
7. 请求权限必须非零且只含已定义位；Check 只在请求权限是 Allowed 结果的子集时返回 nil，否则返回 ErrAccessDenied。
8. 回退只弹出最近提交的一层，并立即恢复上一层的有效权限；草稿不参与回退，回退空栈返回 false，原先被上层拒绝的路径在回退后立即重新可见。
9. 快照按提交顺序保存已提交层，同时保存草稿层；恢复时校验层标识唯一、每条规则规范化、权限逐层只收窄。恢复出的草稿仍是草稿，不参与 Allowed 计算，也不能直接当作已生效层。
10. 快照损坏、版本不符、权限放宽或规则字段矛盾时返回 ErrBadSnapshot，且原栈与草稿一点不变，恢复前的栈、草稿和有效掩码都不能被部分覆盖。
11. 提交与回退都在同一把锁内完成；两个权限集合互不为子集的草稿并发提交时只能有一个成功，另一个返回 ErrWidenForbidden，有效权限不得出现两者并集。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死；所有判定只依赖内存中的层与路径，不读取真实文件系统。交回逐层权限交集、最深前缀命中表以及快照恢复后的草稿状态。

## 运行方式

```bash
go test ./...
```
