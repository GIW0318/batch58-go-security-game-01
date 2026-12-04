# batch58-go-safety-net-07

模块路径：`gsb/batch58-go-safety-net-07`
包名：`task`
实现文件：`quic_path_guard.go`
用例目录：`tests/`

## 题面

NAT 重绑定后连接没有切换路径，仍向旧地址发送；新地址在地址验证完成前就被当作可用出口，放大预算没有生效，少量伪造包就让服务端向未知地址回送数十倍字节；挑战回执被重复提交时，一条路径被多次确认。现有实现只记录地址列表，没有路径状态机，也没有按路径累计的字节预算。需要把候选路径、挑战值、迁移与放行预算收敛为可审计的防护状态机。范围是 gsb/batch58-go-safety-net-07 的 quic_path_guard.go，包名 task，核心类型 QuicPathGuard，负责路径登记、挑战下发、回执验证、迁移、字节预算与快照。

公开接口：
NewQuicPathGuard(cfg PathConfig) (*QuicPathGuard, error)
Config() PathConfig
Open(id string, addr PeerAddress) (PathInfo, error)
Challenge(id, token string, now int64) (Challenge, error)
Receive(id, token string, now int64) (PathInfo, error)
Migrate(id string) (PathInfo, error)
RecordReceived(id string, bytes int64) error
AllowSend(id string, bytes int64) (bool, error)
Expire(now int64) int
Retire(id string) error
Path(id string) (PathInfo, bool)
ActivePath() (PathInfo, bool)
Stats() PathStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求路径上限大于零、放大系数至少为 1、验证存活帧数大于零、最大尝试次数大于零，否则返回 ErrInvalidConfig。
2. Open 要求路径标识与主机名非空、端口在 1 到 65535 之间，否则返回 ErrInvalidPath；标识重复返回 ErrPathExists；路径表已满返回 ErrPathLimit；新路径处于待验证状态，收发字节数都为 0。
3. Challenge 只接受待验证或验证中的路径，未知路径返回 ErrUnknownPath，空挑战值或负帧号返回 ErrInvalidPath；下发后路径进入验证中，记录挑战值、绝对截止帧号并重置尝试次数。
4. Receive 只接受验证中的路径，其他状态返回 ErrPathState，未知路径返回 ErrUnknownPath；当前帧号达到或超过截止帧号时路径转为失败并返回 ErrPathExpired。
5. 回执与挑战值不符时累计一次尝试并返回 ErrTokenMismatch；尝试次数达到上限时路径转为失败，后续回执返回 ErrPathState。
6. 回执正确时路径转为已验证并标记挑战值已消费，但不会自动成为活动路径；活动路径仍由 Migrate 决定。
7. Migrate 只接受已验证或已经活动的路径；待验证或验证中返回 ErrPathNotValidated，未知返回 ErrUnknownPath；迁移成功后旧活动路径转为退役，新路径成为唯一活动路径。
8. 迁移后旧活动路径保留可查询信息，但不再参与放行预算判定，也不能直接恢复为活动路径。
9. 重新下发挑战值会替换挑战值并重置尝试次数，旧挑战值不能再通过验证。
10. 未验证路径的发送上限为累计接收字节乘以放大系数；超出返回 ErrAmplificationBudget；已验证或活动路径不受该上限约束；非正字节数返回 ErrInvalidBytes，失败或退役路径返回 ErrPathState。
11. Expire 只把处于验证中且到达截止帧号的路径转为失败并返回条数；待验证路径没有截止帧号，不因扫描而失败。
12. 快照包含配置、活动路径标识与全部路径状态；恢复后活动路径、状态与字节计数一致；损坏、活动标识与路径不一致或出现多条活动路径的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：回执验证与状态迁移必须原子（并发/原子）；放大预算按路径累计接收与发送字节（上限/预算）；同一挑战值的并发回执只能有一个成功（并发/原子）；快照恢复不得产生多条活动路径（快照/恢复）。

交付时给出迁移前后活动路径的标识，以及未验证路径在预算边界上的放行结论；随包测试全部通过，不得修改测试、跳过或按固定输入写死；只做本地实现，仅依赖标准库。

## 运行方式

```bash
go test ./...
```
