# batch58-go-safety-sys-03

模块路径：`gsb/batch58-go-safety-sys-03`
包名：`task`
实现文件：`kernel_module_arbiter.go`
用例目录：`tests/`

## 题面

集中加载若干内核模块后出现两类事故：某个模块声明的依赖尚未载入就被放行，提交后访问依赖符号时整机失稳；运维以高权限卸载仍被其他模块引用的模块，依赖它的功能在同一时刻全部报错。另有一次，同一模块以不同参数被提交了两次，两次都显示成功，实际只运行一份，后一次参数覆盖前一次；签名时间晚于当前时刻的请求也被接受。模块加载需把审批与载入分开，并在提交时重新核对依赖、签名时效与使用中的引用。

范围是 `gsb/batch58-go-safety-sys-03` 的 `kernel_module_arbiter.go`，包名 `task`，核心类型 `KernelModuleArbiter`，负责签名校验、依赖闭包、审批到期、载入代次与卸载保护。公开接口：
NewKernelModuleArbiter(cfg ModuleArbiterConfig) *KernelModuleArbiter
Config() ModuleArbiterConfig
SetNow(now time.Time)
Request(req ModuleRequest) (ModuleDecision, error)
Commit(name string) (ModuleRecord, error)
Discard(name string) error
Unload(name string) error
Lookup(name string) (ModuleRecord, bool)
LoadedModules() []ModuleRecord
AcquireUse(name string) (ModuleLease, error)
ReleaseUse(leaseID string) error
InUseCount(name string) int
ApprovalCount() int
LoadedCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() ModuleStats

需要落地的行为：
1. 模块名、版本、签名、签名者必须非空，否则返回 ErrInvalidRequest；签名者须在可信名单内，否则返回 ErrUntrustedSigner；签名时间晚于当前时刻，或距当前时刻超过审批时效，返回 ErrSignatureStale；这些校验先于依赖校验。
2. 已载入的同名模块再次请求返回 ErrModuleLoaded；依赖未载入返回 ErrDependencyMissing；依赖声明含模块自身，或依赖链回到本模块，返回 ErrDependencyCycle；依赖链深度超过上限返回 ErrDependencyDepth。
3. 通过校验的请求生成一条待消费审批，状态为已批准，到期时刻等于当前时刻加审批时效；同一模块同时只有一条待消费审批，后一次请求替换前一次。
4. Commit 只消费本模块当前的待消费审批；没有审批返回 ErrApprovalNotFound，当前时刻到达或超过到期时刻返回 ErrApprovalExpired；成功后返回载入记录并移除审批，载入代次从 1 开始逐次递增。
5. 提交时再次确认依赖仍处于已载入状态，且已载入数量未达到配置上限，否则分别返回 ErrDependencyMissing 与 ErrCapacity；失败不消耗审批，也不改变任何已载入记录。
6. 同一模块的并发提交只能有一个成功，其余返回 ErrModuleLoaded；成功记录的版本、参数、依赖与签名者必须来自被消费的审批。
7. AcquireUse 只为已载入模块签发使用租约，返回租约标识、模块名与载入代次，并把使用计数加一；未知模块返回 ErrModuleNotFound。
8. ReleaseUse 只接受当前代次且尚未释放的租约；重复释放、未知租约或代次不匹配返回 ErrLeaseStale，且不得减少任何计数；租约与载入代次绑定。
9. Unload 在模块仍有使用租约时返回 ErrModuleInUse；仍有已载入模块把它列为依赖时返回 ErrDependentLoaded；两种情况都不得改变状态。
10. 卸载成功后模块从载入集合移除；重新载入必须重新请求审批，旧审批与旧代次租约都不得作用于新代次；Lookup 对未载入模块返回 false；Discard 只撤销当前待消费审批，没有审批返回 ErrApprovalNotFound。
11. 快照覆盖已载入记录的版本、参数、依赖、签名者、载入代次与使用中租约，以及待消费审批的绝对到期时刻；恢复是整体替换，恢复后审批仍按原到期时刻判定，已载入代次不变；损坏载荷返回 ErrBadSnapshot 且状态不变。
12. 时间只来自 SetNow，不读系统时钟；查询返回副本，调用方改返回值不得影响内部状态。

硬约束：提交与载入必须原子完成；每个节点有载入上限与依赖深度上限；租约、代次与审批到期共同保证顺序；快照恢复按绝对时刻整体替换。验收时交回三组证据：同一模块两次并发提交的结果、依赖未装载时提交被拒的错误码、卸载受阻后释放租约的计数变化；再给出一次损坏快照恢复前后的载入集合。

## 运行方式

```bash
go test ./...
```
