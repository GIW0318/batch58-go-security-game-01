# batch58-go-safety-net-08

模块路径：`gsb/batch58-go-safety-net-08`
包名：`task`
实现文件：`quic_cid_registry.go`
用例目录：`tests/`

## 题面

跨网络切换的连接在地址变化后仍然收到旧路径的包，边缘节点把其中一个包当成合法数据转发，随后同一连接出现两个互不相同的活动路径，攻击者可以借地址迁移把流量引到自己的路径；排查时发现，已经宣告退役的连接标识仍在接收流量，而新分配的标识只在部分节点生效。另一个现象是路径校验凭据被重复使用，第二次使用没有触发任何拒绝。范围是 gsb/batch58-go-safety-net-08 的 quic_cid_registry.go，包名 task，核心类型 QuicCIDRegistry，负责本地标识签发、对端标识登记、退役水位、入站路径裁决与路径校验。

公开接口：NewQuicCIDRegistry(cfg CIDConfig) *QuicCIDRegistry；Config() CIDConfig；SetNow(now time.Time)；IssueLocal(seq uint64, cid string) (LocalCID, error)；RegisterPeer(seq uint64, retirePriorTo uint64, cid string) (PeerCID, error)；RetireLocal(cid string) bool；RetirePeer(cid string) bool；AdvancePeerRetirePriorTo(seq uint64) (int, error)；RouteInbound(cid string, path PathInfo) (RouteDecision, error)；ConfirmPath(token string, path PathInfo) (bool, error)；LookupLocal(cid string) (LocalCID, bool)；LookupPeer(cid string) (PeerCID, bool)；ActiveLocalCount() int；ActivePeerCount() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 标识不能为空；本地标识序号必须严格大于上一次本地序号，否则返回 ErrSeqNotIncreasing；标识在本地与对端两个集合内全局唯一，重复返回 ErrCIDExists。
2. 活动本地标识数量受 MaxActiveLocal 限制，达到上限返回 ErrLocalLimit，不得驱逐仍活动的标识；退役后释放名额。
3. 对端登记要求序号严格递增；retirePriorTo 不得大于本次序号，也不得小于当前退役水位，否则返回 ErrInvalidRetirePriorTo；低于水位的序号返回 ErrCIDRetired。
4. 对端登记先按 retirePriorTo 计算将退役的旧标识，再把本次标识计入活动数量；若结果超过 MaxActivePeer，整次登记失败且水位、序号与既有状态都不改变。
5. 退役水位只会前进；AdvancePeerRetirePriorTo 低于当前水位返回 ErrInvalidRetirePriorTo，成功时退役全部序号低于新水位的对端标识并返回条数。
6. RetireLocal 与 RetirePeer 对未知或已退役标识返回 false；退役本地标识同时丢弃其路径绑定，但标识字符串永久保留为墓碑，不得重新签发。
7. 入站只认本地标识：未知返回 ErrUnknownCID，已退役返回 ErrCIDRetired；对端身份为空或远端地址为空返回 ErrInvalidRequest，对端身份与配置不符返回 ErrPeerMismatch。
8. 新地址的第一个包不得直接放行，必须返回 challenge 动作与一次性校验凭据；校验凭据到期时刻等于当前时刻加 ChallengeTTL；已绑定且未过期的地址直接放行。
9. 路径迁移期间，旧地址在绑定未过期前仍可放行；新地址只有在凭据确认后才替换绑定，替换完成后旧地址再次入站必须重新接受校验；绑定超过 BindingTTL 后自动失效。
10. ConfirmPath 校验凭据必须匹配标识、地址与对端身份，且未使用、未过期；过期返回 ErrChallengeExpired，地址不符或重复使用返回 ErrChallengeInvalid。
11. 同一个标识与地址重新发起校验时，此前未使用的校验凭据立即作废，只有最新凭据可用。
12. 快照覆盖两类标识、两个序号水位、退役水位、路径绑定与校验凭据；恢复后序号水位与退役水位不得回退，已绑定地址仍直接放行。恢复空载荷或损坏结构返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一序号的并发签发只能有一个成功（并发/原子）；活动标识数量与对端退役水位共同构成上限（上限/预算）；快照恢复保留序号与退役水位，任何退役标识不得复活（快照/恢复、幂等/顺序）。交付时给出一次地址迁移前后旧地址与新地址的裁决对照，以及退役水位推进后旧标识的入站结论。

## 运行方式

```bash
go test ./...
```
