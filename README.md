# batch58-go-safety-net-11

模块路径：`gsb/batch58-go-safety-net-11`
包名：`task`
实现文件：`h2_header_block_guard.go`
用例目录：`tests/`

## 题面

线上接入层在晚高峰被一条连接拖垮：对端用极少的字节反复引用同一个动态表项，解码后的头部列表在内存里膨胀到几十兆，转发协程卡在扩容上，同一条连接上的其它请求一起超时；另一条连接把头部块拆成多段并与其它流交错，块状态互相覆盖，后续请求带着残缺头部通过鉴权。更麻烦的是，表大小更新出现在字段之后仍被接受，出错后连接继续接收新块，审计只能看到最终结果，无法还原放大的路径。范围是 gsb/batch58-go-safety-net-11 的 h2_header_block_guard.go，包名 task，核心类型 H2HeaderBlockGuard，负责动态头部表插入与淘汰、每流头部块组装、表大小更新、索引放大防护与失败关闭。

公开接口：NewH2HeaderBlockGuard(cfg HeaderGuardConfig) *H2HeaderBlockGuard；Config() HeaderGuardConfig；BeginBlock(streamID int) error；AppendField(streamID int, field HeaderField) error；EndBlock(streamID int) (BlockResult, error)；TableEntries() []HeaderEntry；TableSize() int；Failed() bool；ActiveBlocks() int；Stats() HeaderGuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. streamID 不为正返回 ErrInvalidStream，活跃块数保持为零，连接不被判为失败。
2. 同一流重复打开返回 ErrBlockOpen，已打开的块保持不变；空块结束时报告字段数为零。
3. 同时打开的块数达到 MaxConcurrentBlocks 返回 ErrBlockBudget；并发打开同一流只允许一个成功，其余返回 ErrBlockOpen。
4. 对没有打开块的流追加字段返回 ErrNoBlock，属于调用方错误，不把连接置为失败。
5. literal_incremental 字段插入动态表，表项大小按名字长度加值长度加三十二计算，新表项排在最前；插入超出当前表上限时从最旧表项开始淘汰，被淘汰项不再参与索引匹配。
6. table_size_update 必须是块内第一个字段，取值在零到 MaxTableSize 之间；超过上限返回 ErrTableSize，收缩时淘汰最旧表项。
7. indexed 字段必须精确命中动态表或静态表的名字与值，未命中返回 ErrIndexMissing 并让连接失败。
8. indexed 字段按名字加值计入解码字节、线上字节只计一；literal 字段的线上字节比解码字节多二；结束块报告字段数、索引引用数、淘汰次数与表大小。
9. 单个块解码后的字节数超过 MaxHeaderListSize 返回 ErrHeaderListBudget 并让连接失败。
10. 同一表项在一个块内被索引引用超过 MaxIndexReuse 次返回 ErrCompressionBomb 并让连接失败。
11. 任一头部错误都把连接置为失败关闭，之后打开块、追加字段、结束块都返回 ErrConnectionFailed。
12. 快照包含表、当前表上限、打开中的块与失败标记，恢复后条目顺序、表大小与失败标记一致，损坏字节或空字节返回 ErrBadSnapshot 且原状态不变。

硬约束：动态表插入、淘汰、块计数与预算判定必须在同一临界区内原子完成，并发打开同一流只能有一个成功，拒绝时不得留下半个表项或半个块；表大小更新与字段追加严格遵守块内顺序，失败关闭不可逆；字段数、头部列表字节、表大小与并发块数都有硬上限，预算判定先于写入；快照与恢复保留表项顺序与失败标记，损坏输入不能破坏原有状态。

验收：交回索引放大被拒时的错误码、表大小更新后的条目顺序、失败关闭后的操作结果与恢复后的表状态；本地自测全部通过；不得放宽表上限或按固定头部名写死，只做本地实现。

## 运行方式

```bash
go test ./...
```
