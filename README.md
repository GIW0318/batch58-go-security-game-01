# batch58-go-safety-net-01

模块路径：`gsb/batch58-go-safety-net-01`
包名：`task`
实现文件：`flow_state_warden.go`
用例目录：`tests/`

## 题面

没有登记过的回程 SYN-ACK 被直接放行，外部扫描借这条路径穿过了只看出站规则的防护策略；已经收到 FIN 的流仍按已建立状态不断续期，半关闭连接长期占住表项；同一来源连续新建流后，其他来源的合法新流开始被拒绝。需要在模块 `gsb/batch58-go-safety-net-01` 的文件 `flow_state_warden.go` 中实现包名 `task`、核心类型 `FlowStateWarden` 的有状态流表：发起方向的首包建表，回程只按已登记流放行，关闭报文推进状态，截止时刻按状态分别计算。

公开接口：
NewFlowStateWarden(cfg FlowConfig) *FlowStateWarden
Config() FlowConfig
SetNow(now time.Time)
Admit(packet FlowPacket) (FlowVerdict, error)
Close(key FlowKey) error
Lookup(key FlowKey) (FlowEntry, bool)
SweepExpired() int
FlowCount() int
CountBySource(sourceAddr string) int
Stats() FlowStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 五元组要求源地址、目的地址非空，端口在 1 到 65535 之间，协议只接受 tcp 与 udp；方向只接受 out 与 in；TCP 标志只接受 SYN、SYN-ACK、ACK、FIN、RST，UDP 标志必须为空；不合法返回 ErrInvalidFlow 且不建表。
2. 没有表项时，只有发起方向的 TCP SYN 或 UDP 首包能建表；回程报文返回拒绝，原因为 unsolicited；其他发起方向首包拒绝，原因为 invalid-new-flow。
3. 新建表项的截止时刻等于当前时刻加新建存活期，状态为 new，包数从 1 开始，发起来源按五元组的源地址记录。
4. 新建态收到回程 SYN-ACK 时推进到 established，截止时刻等于当前时刻加已建立存活期；UDP 的回程首包同样推进到 established；新建态收到其他报文一律拒绝。
5. 已建立态的合法报文一律放行，并把截止时刻刷新为当前时刻加已建立存活期；FIN 或 RST 把状态推进到 closing，截止时刻等于当前时刻加关闭存活期。
6. 关闭态报文仍放行，但不再刷新截止时刻；到达关闭截止时刻后表项视为不存在，后续回程按未登记处理。
7. 查询、活动计数与来源计数只统计未过截止时刻的活动表项；到期表项在下一次裁决或清扫时移除；Stats 返回活动数、各状态计数与累计放行、拒绝次数。
8. 同一来源的活动表项达到来源上限时，该来源的新建返回拒绝，原因为 source_budget；该来源已有表项的回程不受影响。
9. 全局活动表项达到上限时，新建返回拒绝，原因为 table_budget；拒绝前先移除已过截止时刻的表项，清理后仍满才拒绝，且不得驱逐仍活跃的表项。
10. 同一五元组的重复 SYN 是幂等的：不新建第二条表项、不延长截止时刻，只累加包数。
11. Close 把活动表项置为 closing 并设定关闭截止时刻；未知或已过期的五元组返回 ErrFlowNotFound；重复关闭不延长截止时刻。
12. Restore 对损坏载荷返回 ErrBadSnapshot 且现有内容不变；快照恢复是整体替换，不逐条合并。

硬约束：同一五元组的并发首包只能创建一个表项，状态推进与计数在同一步完成（并发/原子）；每来源活动表项与全局活动表项各有固定上限，达到上限只拒绝新流，不驱逐活跃表项（上限/预算）；快照保留每条流的状态、发起来源、最近活动与绝对截止时刻，恢复后关闭态不得回到已建立（快照/恢复）。

结果清单应包含并发首包的建表计数、回程报文在截止时刻的裁决，以及来源预算与全局表项满时的拒绝原因。

## 运行方式

```bash
go test ./...
```
