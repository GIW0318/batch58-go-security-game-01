# batch58-go-safety-sys-08

模块路径：`gsb/batch58-go-safety-sys-08`
包名：`task`
实现文件：`core_dump_gate.go`
用例目录：`tests/`

## 题面

一次进程崩溃后，转储文件出现在共享目录里，体积远大于预期，排查发现凭据页与密钥页没有被剔除；同一天两个租户同时崩溃，第二个转储把磁盘预算挤爆，而第一个转储在写入前已经预留了整块空间却没有结算差额。另一个现象是策略在转储开始后被修改，已经开始的转储却按新策略结算，导致同一份转储前后口径不一致。范围是 gsb/batch58-go-safety-sys-08 的 core_dump_gate.go，包名 task，核心类型 CoreDumpGate，负责工作负载策略、租户预算、转储预留、提交结算、终止释放与快照恢复。

公开接口：NewCoreDumpGate(cfg DumpConfig) *CoreDumpGate；Config() DumpConfig；SetNow(now time.Time)；SetPolicy(p Policy) error；SetTenantQuota(tenant string, bytes int64) error；BeginDump(req DumpRequest) (DumpGrant, error)；CommitDump(grantID, checksum string, size int64) (DumpRecord, error)；AbortDump(grantID string) (bool, error)；PurgeDump(grantID string) (int64, bool)；SweepExpired() int；Lookup(grantID string) (DumpRecord, bool)；QuotaUsed(tenant string) int64；ActiveCount(tenant string) int；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Policy 的工作负载与版本非空、MaxBytes 不得为负，否则 ErrInvalidRequest；同一工作负载再次设置策略为整体替换；租户预算不得为负，未显式设置的租户使用 DefaultQuotaBytes，预算下调只影响之后的申请。
2. BeginDump 要求工作负载与租户非空，区域名非空且大小非负；未知策略返回 ErrPolicyNotFound，禁用策略返回 ErrPolicyDisabled。
3. 区域类别精确为 secret 或 credential 的字节计入剔除量，其余计入本次预留量；预留量大于策略 MaxBytes（MaxBytes 为正时）返回 ErrDumpTooLarge。
4. 租户已用额度等于活动预留量与已提交量之和；预留量使总额超过租户预算返回 ErrQuotaExceeded；同一租户活动转储数达到 MaxActivePerTenant 返回 ErrConcurrencyLimit。
5. 同一个租户的两个并发申请只能有一个拿到最后一份预算，另一个得到 ErrQuotaExceeded，且已用额度只增加一次。
6. 提交要求校验和非空；未知标识返回 ErrGrantNotFound，非活动状态返回 ErrGrantClosed；提交大小不得为负且不得超过预留量，超出返回 ErrDumpTooLarge 并保持活动状态。
7. 提交成功把状态改为 committed，记录实际字节与策略版本，预留与实际之差立即退回租户额度；同一标识再次提交返回 ErrGrantClosed。
8. 到达或超过到期时刻仍提交返回 ErrGrantExpired，转储转为 expired 并释放预留；转储到期时刻等于开始时刻加 GrantTTL；到期扫描只处理活动转储，重复扫描返回零。
9. 终止只对活动转储生效并释放预留，重复终止返回 false；未知标识返回 ErrGrantNotFound。
10. 清理只对 committed 生效，释放实际提交字节并返回释放量；重复清理返回 0 与 false，已清理记录保留为墓碑并不得再次计入额度。
11. 策略在转储开始后被修改时，已经发出的转储仍按开始时的策略版本与策略上限结算，提交不得读取新策略；租户预算下调也不回裁已占用的额度。
12. 快照覆盖策略、租户预算、全部转储与标识序列；恢复后活动、已提交、已终止、已过期与已清理状态保持，标识序列不回退，活动转储仍可按原预留提交。恢复空载荷或损坏结构返回 ErrBadSnapshot 且现有状态不变。

硬约束：预留与额度校验必须原子完成（并发/原子）；单次上限与租户预算共同约束（上限/预算）；策略版本与剔除字节在开始时快照、提交不得重算（快照/恢复）。交付时给出一次预留、提交与差额退回前后的额度变化，以及到期提交与重复清理的结论。

## 运行方式

```bash
go test ./...
```
