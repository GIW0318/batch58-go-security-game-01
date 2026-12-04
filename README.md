# batch58-go-game-render-03

模块路径：`gsb/batch58-go-game-render-03`
包名：`task`
实现文件：`query_pool_reader.go`
用例目录：`tests/`

## 题面

渲染器在回读遮挡查询时出现异常：GPU 尚未完成上一帧，结果就被当成有效值参与可见性判定，画面出现整块闪烁；一个查询槽释放后又被新帧复用，旧句柄仍能读到新查询的结果；某帧被标记为不连续，但该帧的部分结果仍被上报到上层。还有一次，单帧结果数量超过读取预算，后一半结果在下一次读取时被当成新结果重复上报。需要把帧就绪、槽代次、整体失效与分轮回读管清楚。

范围是 `gsb/batch58-go-game-render-03` 的 `query_pool_reader.go`，包名 `task`，核心类型 `QueryPoolReader`，负责帧登记、查询槽分配、完成标记、结果回读与快照恢复。公开接口：
NewQueryPoolReader(cfg QueryPoolConfig) *QueryPoolReader
Config() QueryPoolConfig
BeginFrame(frame int64) error
Submit(frame int64, kind, label string, value uint64) (QueryHandle, error)
CompleteFrame(frame int64) (int, error)
MarkDisjoint(frame int64) error
Resolve(frame int64) ([]QueryResult, error)
Read(handle QueryHandle) (QueryResult, bool)
Release(handle QueryHandle) error
PendingCount() int
Reset() int
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() QueryStats

需要落地的行为：
1. BeginFrame 的帧号必须严格递增，回退或重复返回 ErrFrameOrder；同时未完成的帧数达到配置上限返回 ErrFrameLimit；完成一帧后可以继续登记新帧。
2. Submit 只接受已登记且尚未完成的帧，未知帧返回 ErrFrameNotFound，已完成帧返回 ErrFrameCompleted；查询类型只接受 occlusion 与 timestamp，查询名必须非空，否则返回 ErrInvalidQuery。
3. 提交时分配编号最小的空闲查询槽，记录单调提交序号，返回带槽位与代次的句柄；每个槽的代次从 1 开始，每次复用加一，旧句柄随代次变化失效。
4. 所有占用槽都被未释放查询占满时，新的提交返回 ErrPoolFull；释放一个槽后同一帧不能再提交，必须等下一个已登记帧。
5. CompleteFrame 要求帧已登记，未知帧返回 ErrFrameNotFound，重复完成返回 ErrFrameCompleted；完成顺序不要求与登记顺序一致；成功后返回该帧完成的查询数量。
6. Resolve 只对已完成帧开放，未完成返回 ErrQueryInFlight；整帧被标记不连续时返回 ErrDisjoint；每次最多返回配置数量的尚未上报结果，按提交序号升序。
7. 同一帧的 Resolve 可以多次调用，每次继续上报下一轮；该帧全部结果都已上报后再次调用返回 ErrFrameResolved；没有查询的已完成帧返回空结果并视为已上报。
8. MarkDisjoint 只对已完成帧生效，未完成返回 ErrQueryInFlight；标记后整帧结果全部失效，Resolve 返回 ErrDisjoint，该帧任何句柄的 Read 都返回 false，重复标记幂等。
9. Read 只返回已经上报的槽结果；未完成、已完成未上报、整帧不连续、槽已释放或代次不匹配都返回 false；读取不消耗结果，重复读取返回同一值。
10. Release 只接受已上报的句柄；仍在飞的查询返回 ErrQueryInFlight，已完成但未上报返回 ErrQueryNotSurfaced，未知或代次不匹配返回 ErrQueryStale；成功后槽回到空闲集合并推进代次。
11. Reset 释放全部帧与槽，推进所有槽代次，返回被释放的占用槽数；重置后旧句柄全部失效，帧号重新从任意更大的值开始登记。
12. 快照覆盖帧号、完成与不连续标记、已上报序号、槽占用、代次与提交序号；恢复是整体替换，恢复后未完成帧仍未完成、已上报结果不重复；损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：登记、提交、完成、上报与释放必须原子完成，并发提交不能把同一槽分配给两个查询；未完成帧数、槽数与单轮上报数量都有上限；回读严格按提交序号推进；快照按帧状态整体恢复。交付时给出同一帧三轮上报的数量与顺序、整帧不连续前后的读取结论，以及一个槽释放再复用后新旧句柄的读取差异。

## 运行方式

```bash
go test ./...
```
