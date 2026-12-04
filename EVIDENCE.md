# KernelModuleArbiter 落地与验收证据

模块路径：`gsb/batch58-go-safety-sys-03`，包名 `task`。
实现文件：`kernel_module_arbiter.go`（全部 12 条行为落地）。
附加边界测试：`kernel_module_arbiter_extra_test.go`（根包 `package task`）。
可复跑证据程序：`examples/kernel-module-evidence/main.go`，原始输出见
`examples/kernel-module-evidence/evidence-output.txt`。

## 设计要点

- 审批与载入分离：`Request` 只做校验并写入每个模块唯一的待消费审批槽
  `approvals[name]`（含完整请求快照、`ApprovedAt`、绝对 `ExpiresAt`）；
  `Commit` 在同一把 `sync.Mutex` 内完成“复核 -> 消费审批 -> 写载入记录”，
  提交与载入原子完成，失败路径不删审批、不动任何载入记录。
- 校验顺序：非空字段（`ErrInvalidRequest`）→ 可信签名者（`ErrUntrustedSigner`）
  → 签名时间窗（未来或龄期超过 `ApprovalTTL` 为 `ErrSignatureStale`）→
  同名已载入（`ErrModuleLoaded`）→ 依赖闭包（`ErrDependencyCycle` /
  `ErrDependencyDepth`）。
- 依赖闭包沿“新请求声明 + 已载入记录 + 待消费审批”的声明图做最长路径与
  栈色环检测；未知依赖视为叶子，是否已载入由 `Commit` 二次复核
  （`ErrDependencyMissing`），容量由 `len(modules) >= MaxLoaded` 判定
  （`ErrCapacity`）。
- 代次：每模块维护 `genSeq[name]`，首次载入为 1，卸载后再载入递增；租约
  绑定 `(module, generation)`，释放时校验存在性与代次匹配，重复/未知/代次
  不匹配一律 `ErrLeaseStale` 且不减计数。
- 卸载保护：存在未释放租约 → `ErrModuleInUse`；存在其他已载入模块把它
  列为直接依赖 → `ErrDependentLoaded`；两类拒绝均为只读检查，状态不变。
- 时间只来自 `SetNow`，实现中无 `time.Now`；所有查询返回深拷贝
  （切片/Map 均复制），调用方改返回值不影响内部状态；`Config()` 同样返回副本。
- 快照为带 `format/version/sha256(checksum)` 的 JSON 信封，覆盖载入记录
  （版本/参数/依赖/签名者/代次/`LoadedAt`/Uses）、在用租约、待消费审批的
  完整请求与绝对到期时刻，以及 `genSeq/leaseSeq`；`Restore` 先全部解析、
  校验（魔数/版本/校验和/重名/引用完整性/租约代次一致）到临时对象，全部
  通过后才整体替换；任何损坏返回 `ErrBadSnapshot` 且现网状态不变。

## 验证命令与结果

本沙箱默认 `GOCACHE` 指向只读路径且 `/tmp` 已满，故使用工作区内缓存：

```bash
export GOCACHE=$PWD/.gocache GOTMPDIR=$PWD/.gotmp TMPDIR=$PWD/.gotmp
gofmt -l kernel_module_arbiter.go kernel_module_arbiter_extra_test.go \
      examples/kernel-module-evidence/main.go   # 无输出
go vet ./...                                      # 通过
go test ./... -count=1                            # 两个包均 ok
go test -race ./... -count=1                     # 两个包均 ok，无 DATA RACE
go test ./tests -count=50                         # 并发用例 50 次重复通过
go test -race . -count=1                          # 根包附加用例通过
go run ./examples/kernel-module-evidence          # 证据场景全部执行完成
go run -race ./examples/kernel-module-evidence    # 无竞态
```

随仓 `tests/test_kernel_module_arbiter_test.go` 的 15 条验收用例全部通过，
包括 `TestConcurrentCommitSingleWinner`（12 worker 恰好 1 个成功，其余
`ErrModuleLoaded`，`LoadedCount==1`）。

## 证据 1：同一模块两次并发提交

复跑：`go run ./examples/kernel-module-evidence`（场景一，2 个 goroutine
经 start barrier 同时 `Commit("alpha")`，共用同一条审批）。

```text
================ 证据1：同一模块两次并发提交 ================
  并发提交 #1: 被拒 -> module already loaded (errors.Is(ErrModuleLoaded)=true)
  并发提交 #2: 成功 -> name=alpha generation=1 version=1.0.0 signer=signer-a parameters=map[mode:safe]
  汇总: 成功数=1 (期望1) LoadedCount=1 ApprovalCount=0 Lookup=true generation=1
  -- 附：同一模块两次请求携带不同参数，后一次替换前一次审批 --
  第二次 Request 决策: status=approved expiresAt=2026-12-05T09:10:00Z ApprovalCount=1
  Commit 载入唯一记录: generation=1 mode="second-params" (期望 second-params) LoadedCount=1
  对已载入模块再次 Commit: module already loaded (errors.Is(ErrModuleLoaded)=true)
```

结论：并发提交严格单赢家，败者得到 `ErrModuleLoaded`；同一模块两次不同参数
请求只保留一条审批，提交记录的参数来自后一次审批，实际只运行一份。
（每次复跑哪个 goroutine 胜出由调度决定，成功数恒为 1。）

## 证据 2：依赖未装载时提交被拒的错误码

```text
================ 证据2：依赖未装载时提交被拒 ================
  Request(demo, depends=[dep-a]) 校验通过并生成审批: status=approved expiresAt=2026-12-05T09:10:00Z
  提交前: ApprovalCount=1 LoadedCount=0
  Commit(demo) 返回错误: module dependency not loaded
  错误码核对: errors.Is(err, ErrDependencyMissing)=true
  失败后状态: ApprovalCount=1 (审批未消耗) LoadedCount=0
  -- 补齐依赖后再次提交（同一审批仍有效） --
  dep-a 载入后 Commit(demo) 成功: generation=1 depends=[dep-a] signer=signer-a
  最终: LoadedCount=2 ApprovalCount=0
```

结论：`Request` 允许“先审批、后补依赖”，`Commit` 复核依赖时返回
`ErrDependencyMissing`，审批保留、载入集合不变；依赖补齐后同一审批可成功提交。

## 证据 3：卸载受阻后释放租约的计数变化

```text
================ 证据3：卸载受阻后释放租约的计数变化 ================
  AcquireUse(alpha): leaseID=lease-1 module=alpha generation=1 acquiredAt=2026-12-05T09:00:00Z
  租约签发后 InUseCount(alpha)=1 LoadedCount=1
  带租约 Unload(alpha): module still in use (errors.Is(ErrModuleInUse)=true)
  受阻后状态不变: InUseCount(alpha)=1 LoadedCount=1
  ReleaseUse(lease-1) 成功
  释放后计数变化: InUseCount(alpha)=0 (1 -> 0) LoadedCount=1
  重复 ReleaseUse 同一租约: module lease is stale (errors.Is(ErrLeaseStale)=true)，计数仍为 0
  租约清零后 Unload(alpha) 成功: LoadedCount=0 Lookup(alpha)=false
```

结论：租约存在时卸载被 `ErrModuleInUse` 拒绝且计数不变；释放后使用计数
`1 -> 0`，重复释放返回 `ErrLeaseStale` 且不减计数，随后卸载成功。

## 证据 4：损坏快照恢复前后的载入集合

目标 arbiter 在恢复前自带一个 `existing` 模块；先尝试恢复垃圾载荷：

```text
  [源 arbiter] 生成快照前的载入集合:
  快照前: LoadedCount=2
    - name=base     version=1.0.0 generation=1 deps=[] signer=signer-a uses=0 parameters=map[mode:safe]
    - name=middle   version=1.0.0 generation=1 deps=[base] signer=signer-a uses=1 parameters=map[mode:safe]
  [目标 arbiter] 损坏恢复前的载入集合（已有状态）:
  损坏恢复前: LoadedCount=1
    - name=existing version=1.0.0 generation=1 deps=[] signer=signer-a uses=0 parameters=map[mode:safe]
  Restore(垃圾载荷): malformed module snapshot (errors.Is(ErrBadSnapshot)=true)
  [目标 arbiter] 损坏恢复失败后的载入集合（必须与恢复前一致）:
  损坏恢复后: LoadedCount=1
    - name=existing version=1.0.0 generation=1 deps=[] signer=signer-a uses=0 parameters=map[mode:safe]
```

同一合法快照恢复（整体替换）后，目标集合变为源集合，且快照中的租约
`lease-1` 可直接释放；对快照做 1 字节翻转或 3/4 截断后恢复均返回
`ErrBadSnapshot`，恢复失败后载入集合保持 `base/middle` 不变：

```text
  Restore(合法快照) 整体替换成功，目标载入集合变为:
  合法恢复后: LoadedCount=2
    - name=base     ... generation=1 deps=[] signer=signer-a uses=0 ...
    - name=middle   ... generation=1 deps=[base] signer=signer-a uses=1 ...
  快照中的租约 lease-1 可在恢复后释放: InUseCount(middle)=0
  Restore(翻转 1 字节的快照): malformed module snapshot (errors.Is(ErrBadSnapshot)=true)
  字节损坏恢复失败后: LoadedCount=2  (base / middle 不变)
  Restore(截断到 3/4 的快照): malformed module snapshot (errors.Is(ErrBadSnapshot)=true)
  截断恢复失败后: LoadedCount=2  (base / middle 不变)
```

另由 `TestExtraSnapshotPendingApprovalUsesAbsoluteExpiry` 验证：快照中
待消费审批的绝对 `ExpiresAt` 跨恢复保留，恢复后把逻辑时钟拨到
`ExpiresAt` 时刻提交得到 `ErrApprovalExpired`，拨回 TTL 内则提交成功且
记录的版本/参数/依赖/签名者全部来自被恢复的审批。
