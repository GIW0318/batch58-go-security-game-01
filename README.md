# batch58-go-safety-other-02

模块路径：`gsb/batch58-go-safety-other-02`
包名：`task`
实现文件：`key_ceremony_quorum.go`
用例目录：`tests/`

## 题面

一次密钥启封仪式中，同一名托管人重复提交自己的份额，系统把两次提交算成两个人，提前达到了法定人数；另一场仪式里，错误份额可以无限次尝试，直到猜中为止；还有已经封存的仪式在恢复快照后重新签发了一张新的凭据，审计记录出现两条封存事件。值班人员只能看到最终状态，无法从转录判断哪一次提交被接受、哪一次被锁定。范围是 gsb/batch58-go-safety-other-02 的 key_ceremony_quorum.go，核心类型为 KeyCeremonyQuorum，负责托管人份额记录、提交裁决、个人尝试预算、法定人数与防篡改转录。构造用 NewKeyCeremonyQuorum(cfg CeremonyConfig)，主要接口包括 OpenCeremony(ceremonyID string, shares []CustodianShare, quorum int) error、SubmitShare(ceremonyID, custodianID, share string) (CeremonyState, error)、Seal(ceremonyID string) (SealReceipt, error)、Abort(ceremonyID, reason string) error、State(ceremonyID string) (CeremonyState, bool)、Transcript(ceremonyID string) ([]TranscriptEntry, bool)、SweepExpired() int、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 仪式标识不能为空且不能重复；托管人标识与份额都不能为空，托管人不能重复，份额摘要不能重复，同一份额摘要只能对应一名托管人；法定人数必须在一到托管人数之间。
2. 托管人数超过 MaxCustodians 时 OpenCeremony 返回 ErrCustodianLimit；成功开仪式的状态为 open，窗口从模块时钟起算 ShareTTL。
3. 份额只保存摘要，不保存明文；同一托管人正确份额只接受一次，重复提交返回 ErrAlreadyAccepted。
4. 未知托管人返回 ErrCustodianUnknown 且不写转录；已锁定托管人返回 ErrCustodianLocked，即使随后提交正确份额也不放行。
5. 错误份额返回 ErrShareMismatch，并消耗该托管人的一次尝试；达到 MaxAttempts 时该托管人转为锁定，本次返回 ErrCustodianLocked，不增大全局法定人数。
6. 每次有效提交按序号追加一条带前序摘要的转录，接受事件记录该托管人的份额摘要；达到法定人数时状态转为 quorum。转录序号从 1 连续递增，任意两条相邻记录都能通过前序摘要衔接。
7. 达到 quorum 后新的提交返回 ErrQuorumReached；未达到法定人数时 Seal 返回 ErrNotQuorum，且不产生凭据。
8. Seal 只执行一次，凭据按接受顺序列出见证人，并带最终转录摘要；见证人顺序必须与接受顺序一致，不能按标识排序。重复 Seal 返回同一凭据，不追加转录。已撤销仪式返回 ErrCeremonyAborted，已过期返回 ErrCeremonyExpired。
9. Abort 只作用于 open 或 quorum，原因不能为空，重复撤销保持成功；撤销保留已接受记录并追加撤销记录，之后提交与封存都被拒绝。
10. 到达窗口边界的同一时刻即视为过期；SweepExpired 把 open 与 quorum 推进为 expired 并只计一次。锁定托管人使剩余可接受人数低于法定人数时，状态转为 unreachable，Seal 返回 ErrQuorumUnreachable。
11. 快照保存全部状态、尝试次数、锁定、转录与凭据；恢复时重算转录链，序号不连续或链摘要不符返回 ErrBadSnapshot 且原状态不变。恢复已封存仪式后再次 Seal 必须返回原凭据且不追加转录；并发提交同一托管人只能被接受一次，并发封存与提交共享同一状态迁移点。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死；所有份额只以摘要形式进入内存状态。交回转录链的逐条摘要、锁定与法定人数推进记录，以及恢复后再次封存的凭据编号。

## 运行方式

```bash
go test ./...
```
