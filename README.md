# batch58-go-safety-net-14

模块路径：`gsb/batch58-go-safety-net-14`
包名：`task`
实现文件：`conntrack_flow_table.go`
用例目录：`tests/`

## 题面


发起方发出的首包在防护流表里建立了记录，服务端回来的同一条连接却被当成新流重新建表，短时间后同一连接出现两条记录；一条已经发出结束标志的连接仍在表里保留很久，期间带数据的包继续通过；表项达到配置上限后，新连接被直接丢弃，而表里大量闲置条目从未被清理。排查发现流键只按发送方向保存，状态迁移没有区分握手、结束与重置，表满时也没有可复现的淘汰规则。请在模块 `gsb/batch58-go-safety-net-14` 的文件 `conntrack_flow_table.go` 中实现包名 `task`、核心类型 `ConntrackFlowTable` 的有状态流表：同一连接的两个方向命中同一条记录，按协议闲置期回收，达到上限时淘汰最久未见的条目。

公开接口：
NewConntrackFlowTable(cfg FlowTableConfig) *ConntrackFlowTable
Config() FlowTableConfig
SetNow(now time.Time)
Observe(pkt Packet) (FlowDecision, error)
Lookup(key FlowKey) (FlowRecord, bool)
CloseFlow(key FlowKey) bool
SweepExpired() int
FlowCount() int
Stats() FlowStats
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 协议只接受 tcp 与 udp；地址为空、端口小于一或大于 65535、UDP 携带 TCP 标志、字节数为负，返回 ErrInvalidPacket。
2. 流键按规范化五元组保存：两个方向中字典序较小的一侧作为记录键，正反任一方向都能查到同一条记录。
3. UDP 首包直接建立已建立态，到期时刻等于当前时刻加 UDP 闲置期；后续包刷新最后见到与到期时刻。
4. TCP 无记录时只有带 SYN 且不带 ACK 的首包可以建流，状态为新建；不带 SYN 的包、同时带 SYN 与 ACK 的包、结束或重置包一律返回 ErrNoFlow 且不建表。
5. 已有 TCP 流：带重置标志立即删除并返回已关闭结论；带结束标志进入关闭中并使用关闭闲置期；其余合法包进入或保持已建立并刷新 TCP 闲置期。
6. 关闭中的流再收到不带重置标志的包仍保持关闭中，不回到已建立，也不延长到期时刻；只有清扫或重置会移除它。
7. 重复 SYN 命中已有新建流时只刷新最后见到与到期时刻，返回未新建，不增加流数。
8. 到期流在 Observe 命中时按不存在处理；显式 SweepExpired 删除所有到期流并返回条数，重复清扫返回零。
9. 表项数达到上限时，新建前按策略淘汰最后见到时刻最早的流；时刻相同按规范化键字典序升序固定选择，淘汰计数加一。
10. 关闭流按正反任一方向删除；不存在返回 false；删除后流数减一，已删除的流再次关闭仍返回 false。
11. 同一键的并发 Observe 只能创建一条记录；创建计数只加一，后续包只刷新该记录。
12. 快照覆盖全部流键、状态、创建与最后见到时刻、绝对到期、包数与字节数；恢复是整体替换，损坏或空载荷返回 ErrBadSnapshot 且现有表不变。

硬约束：同一键的观察、建流与淘汰在同一步完成（并发/原子）；表项总数有上限，达到上限必须按最后见到时刻与规范化键确定性淘汰（上限/预算、确定性/顺序）；流状态与协议闲置期一致，关闭中的流不得回到已建立（幂等/顺序）；快照按绝对到期时刻整体恢复（快照/恢复）。交付时给出正反方向同一条记录的查表结果、关闭与重置后的表项数，以及达到上限时被淘汰条目的选择依据。


## 运行方式

```bash
go test ./...
```
