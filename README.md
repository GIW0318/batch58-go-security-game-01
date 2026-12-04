# batch58-go-safety-sys-06

模块路径：`gsb/batch58-go-safety-sys-06`
包名：`task`
实现文件：`wx_region_guard.go`
用例目录：`tests/`

## 题面

运行时沙箱生成的代码页在写完机器码后直接投入执行，安全扫描发现同一段内存同时可写可执行；解除写保护时仍有执行中的调用正在使用该区段，代码被改写后取到半截指令；可执行内存总量没有上限，反复申请把地址空间耗尽。请在模块 gsb/batch58-go-safety-sys-06 的文件 wx_region_guard.go 中实现包名 task、核心类型 WxRegionGuard 的区段保护模块：区段只能处于可写或可执行之一，两种执行权限彻底隔离，封存与解封受执行租约约束，可执行字节总量受预算约束。

公开接口：
NewWxRegionGuard(cfg WxConfig) *WxRegionGuard
Config() WxConfig
Reserve(id string, size int64) (RegionInfo, error)
Write(id string, offset, n int64) error
Seal(id string) (RegionInfo, error)
Unseal(id string) error
Acquire(id string) (ExecLease, error)
Release(lease ExecLease) error
Free(id string) error
Info(id string) (RegionInfo, bool)
List() []RegionInfo
ExecutableBytes() int64
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() WxStats

需要落地的行为：
1. 区段编号不能为空白且在当前存活期内唯一；长度必须为正；重复预留返回 ErrRegionExists，未知区段上的操作返回 ErrUnknownRegion。
2. 区段长度必须是页大小的整数倍，非对齐长度返回 ErrInvalidRegion；页大小取自配置，配置缺省按 4096 处理。
3. 预留即计入可执行字节预算，尚未封存的区段同样占额；预算不足返回 ErrBudgetExceeded；释放后归还全部字节，区段数量受配置上限约束。
4. 新预留的区段处于可写状态；Write 只允许落在可写区段内，偏移或长度越界返回 ErrOutOfBounds，对可执行区段写入返回 ErrNotWritable。
5. Seal 把可写区段推进到可执行并递增保护代际；对已可执行区段再次封存返回 ErrAlreadySealed。
6. Unseal 把可执行区段退回可写并递增保护代际；仍有执行租约时返回 ErrRegionBusy；对可写区段解封返回 ErrNotSealed。
7. Acquire 只对可执行区段签发租约，租约带区段编号、令牌与当前保护代际；对可写区段签发返回 ErrNotExecutable；每个活跃租约都计入并发数。
8. Release 释放租约；同一租约重复释放不报错也不重复减少并发数；从未签发的令牌返回 ErrUnknownLease。
9. Free 只在没有活跃租约时允许，释放后 Info 返回 false、字节预算归还；仍有租约时返回 ErrRegionBusy。
10. List 按区段编号升序返回；ExecutableBytes 只统计当前处于可执行状态的区段字节，不含可写区段。
11. 快照只覆盖区段编号、长度、状态、保护代际与封存计数，不保存执行租约；恢复后既有租约全部失效，旧租约释放按未知租约拒绝，预算按快照内区段总长度重新占用；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 封存、解封、释放与租约计数必须在同一临界区内裁决；并发操作不得出现同一区段既可写又可执行的中间态，也不得出现租约已释放但并发数未减的双重记账。

硬约束：状态迁移与租约计数同一步裁决（并发/原子）；可执行字节与区段数量同时受预算约束（上限/预算）；快照恢复按绝对占用重建且不复活租约（快照/恢复）。
交付时给出一次封存、解封与释放前后的状态、代际与字节占用，以及存在租约时解封被拒绝的结论；状态与字节占用要能由配置和调用顺序复现，不能按样例写死。

## 运行方式

```bash
go test ./...
```
