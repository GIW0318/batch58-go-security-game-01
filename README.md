# batch58-go-safety-sys-01

模块路径：`gsb/batch58-go-safety-sys-01`
包名：`task`
实现文件：`bpf_program_warden.go`
用例目录：`tests/`

## 题面

两个不同类型的程序被先后挂到同一目标的同一钩子上，后挂载的没有报错，先挂载的却不再生效；撤销一个程序后只改了程序状态，两个目标上的挂载关系仍在继续生效；已撤销程序的编号又被重新登记，旧策略按编号引用时命中了新程序。需要在模块 `gsb/batch58-go-safety-sys-01` 的文件 `bpf_program_warden.go` 中实现包名 `task`、核心类型 `BpfProgramWarden` 的程序准入、挂载与权限回收库：登记时核对类型、许可证与字节码摘要，挂载时按类型和钩子前缀的兼容矩阵裁决，撤销时原子移除全部挂载并留下墓碑。

公开接口：
NewBpfProgramWarden(cfg BpfConfig) *BpfProgramWarden
Config() BpfConfig
SetNow(now time.Time)
RegisterProgram(req BpfProgramRequest) (BpfProgram, error)
RevokeProgram(programID string) (int, error)
Attach(req BpfAttachRequest) (BpfAttachment, error)
Detach(req BpfAttachRequest) error
LookupProgram(programID string) (BpfProgram, bool)
Attachments(targetID string) []BpfAttachment
ProgramCount() int
Stats() BpfStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 程序编号、类型、许可证、字节码摘要都非空；类型只接受 socket_filter、xdp、tracepoint、cgroup_skb；许可证只接受 GPL、Dual BSD/GPL、Dual MIT/GPL；不合法分别返回 ErrInvalidProgram、ErrUnsupportedType、ErrLicenseRejected。
2. 活跃程序数达到上限返回 ErrProgramBudget；同一编号的活动程序重复登记返回 ErrProgramExists；已撤销编号返回 ErrProgramRevoked，墓碑永久阻止复用。
3. 撤销后的程序不占活跃程序名额，但撤销操作本身返回移除的挂载条数；已撤销程序再撤销返回 ErrProgramRevoked。
4. 挂载要求程序已登记且未撤销、目标与钩子非空；未知程序返回 ErrProgramNotFound，已撤销程序返回 ErrProgramRevoked，空字段返回 ErrInvalidAttach。
5. 类型与钩子按固定矩阵匹配：xdp 只配钩子 xdp；tracepoint 只配 tracepoint/ 前缀；cgroup_skb 只配 cgroup/ 前缀；socket_filter 只配 socket/ 前缀；不匹配返回 ErrHookMismatch。
6. 同一目标的同一钩子只能有一个程序；已被占用返回 ErrTargetBusy；不同钩子可以并存，但同一目标的总挂载数仍受目标上限约束。
7. 同一程序挂载数达到单程序上限返回 ErrProgramAttachBudget；同一目标挂载数达到单目标上限返回 ErrTargetAttachBudget；达到上限不得自动迁移已有挂载。
8. 成功挂载返回程序、目标、钩子、挂载代际与挂载时刻；同一目标钩子每次成功挂载代际递增。
9. 程序存在挂载时状态为 attached，最后一个挂载移除后回到 loaded。
10. Detach 只移除完全匹配的程序、目标与钩子；不存在返回 ErrAttachmentNotFound；不能影响同一目标的其他钩子，也不能影响同名程序的其他挂载。
11. RevokeProgram 在一个原子步骤里移除该程序的全部挂载并把状态置为 revoked；对未知程序返回 ErrProgramNotFound。
12. Attachments 按钩子字典序返回目标挂载副本；ProgramCount 只计活跃程序；Stats 返回活跃程序、墓碑、挂载以及累计登记、挂载、卸载和拒绝次数。

硬约束：同一目标钩子的并发挂载只有一个成功，撤销与挂载互斥且撤销级联不得留下半个挂载（并发/原子）；活跃程序数、单程序挂载数与单目标挂载数各有固定上限，达到上限拒绝新操作且不自动迁移已有挂载（上限/预算）；快照保留程序状态、许可证、字节码摘要、全部挂载关系与撤销墓碑，恢复后墓碑仍阻止编号复用（快照/恢复）；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

需要并列给出同一钩子并发挂载的胜负结果、撤销两个挂载后的清空计数，以及撤销编号再次登记时的结论。

## 运行方式

```bash
go test ./...
```
