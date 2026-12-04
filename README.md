# batch58-go-safety-net-09

模块路径：`gsb/batch58-go-safety-net-09`
包名：`task`
实现文件：`ssh_hostkey_guard.go`
用例目录：`tests/`

## 题面

一台服务器更换 SSH 主机密钥后，自动化脚本把新指纹当成首次见面直接固定，攻击者只要抢先呈现自己的密钥就能长期通过；另一台机器同时提供多种算法，旧算法的新指纹把已有算法的固定记录覆盖掉。更麻烦的是，同一台主机换用另一种算法时，旧算法的固定记录被顺带清掉，后续连接在无提示的情况下接受了陌生密钥。范围是 gsb/batch58-go-safety-net-09 的 ssh_hostkey_guard.go，核心类型是 SSHHostKeyGuard，负责主机密钥观察、首次固定、轮换审批、拒绝与吊销。公开接口如下：

NewSSHHostKeyGuard(cfg HostKeyConfig) *SSHHostKeyGuard
Config() HostKeyConfig
SetNow(now time.Time)
Observe(key HostKey) (HostVerdict, error)
ApproveRotation(host, algorithm, fingerprint string) (PinRecord, error)
RejectRotation(host, algorithm, fingerprint string) error
Pin(key HostKey) (PinRecord, error)
RevokeKey(host, fingerprint string) error
Lookup(host, algorithm string) (PinRecord, bool)
HostState(host string) (HostState, bool)
HostCount() int
SweepPending() int
Stats() HostKeyStats
Snapshot() ([]byte, error)
Restore(data []byte) error

HostKeyConfig 含 AllowedAlgorithms、MaxHosts、MaxKeysPerHost、PendingTTL；HostKey 含 Host、Algorithm、Fingerprint；PinRecord 含 Host、Algorithm、Fingerprint、PinnedAt；PendingRotation 含 Host、Algorithm、Fingerprint、SeenAt；HostState 含 Host、Pins、Pending、Blocked、Revoked；HostKeyStats 含 Hosts、Pins、Pending、Revoked、Blocked。

行为与边界：
1. Host、Algorithm、Fingerprint 去空白后任一为空返回 ErrInvalidHostKey；AllowedAlgorithms 非空时，不在列表内的算法返回 VerdictAlgorithmRejected 且不改变任何状态。
2. 主机与算法的组合首次出现时立即固定并返回 VerdictFirstUse；同一指纹再次出现返回 VerdictPinned，固定记录不重复。
3. 同一主机同一算法出现不同指纹时进入待审批并返回 VerdictRotationPending，旧固定保持不变；同一时刻只允许一条待审批，第二条新指纹返回 ErrRotationConflict。
4. ApproveRotation 只接受与待审批完全一致的指纹，成功后替换固定并把待审批清空；没有匹配待审批返回 ErrNoPendingRotation。
5. RejectRotation 把待审批指纹写入该主机的拒绝名单并清空待审批；重复拒绝同一指纹是幂等的；与待审批不一致时返回 ErrNoPendingRotation；之后 Observe 该指纹返回 VerdictBlocked。
6. RevokeKey 移除该指纹的固定、清空匹配的待审批并把指纹写入吊销名单；之后再 Observe 该指纹返回 VerdictRevoked，重复吊销是幂等的。
7. 主机内不同算法各自固定、互不覆盖；每主机固定密钥数超过 MaxKeysPerHost 返回 ErrKeyBudget，新主机数超过 MaxHosts 返回 ErrHostBudget。
8. Pin 用于预置固定：同一指纹重复固定返回原记录，同一主机同一算法已有不同指纹返回 ErrPinExists；已吊销指纹即使显式固定也返回 ErrKeyRevoked。
9. HostState 返回固定、待审批、拒绝与吊销四类记录；未知主机返回 false；HostCount 统计所有仍有任一类记录的主机。
10. SweepPending 清除超过 PendingTTL 的待审批并返回数量；被清除的新指纹再次出现时重新进入待审批，而不是直接拒绝或固定。
11. 快照必须包含固定、待审批、拒绝名单、吊销名单与统计；恢复后上述状态继续生效，而不只是固定记录；Stats 返回主机、固定、待审批、吊销与拒绝计数。
12. Restore 遇到损坏内容、版本不符、重复固定或越界预算返回 ErrBadSnapshot，且保持原状态不变。

硬约束：同一主机的观察、审批、拒绝与吊销必须原子；算法之间独立固定；主机数与主机内密钥数都有硬上限；待审批有明确有效期；快照必须保留吊销与拒绝两类墓碑。拒绝与吊销一旦落盘就不能被后续观察悄悄抹掉。并发 Observe 同一主机同一指纹只能产生一次 VerdictFirstUse。

验收：交回 ssh_hostkey_guard.go 的实现与说明，保证既有验证程序全部通过，不得修改、跳过或按固定输入写死；只做本地实现，只依赖标准库。

## 运行方式

```bash
go test ./...
```
