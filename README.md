# batch58-go-game-render-04

模块路径：`gsb/batch58-go-game-render-04`
包名：`task`
实现文件：`skin_palette_allocator.go`
用例目录：`tests/`

## 题面

同一帧里两个蒙皮角色共用一段骨骼时，后提交的绘制把先提交的骨骼槽位覆盖，角色出现扭曲；上传计数又把同一骨骼重复计算，帧还没画完预算就耗尽；帧结束后槽位没有释放，下一帧从中间开始分配，槽位表的起点在不同帧之间漂移，上一帧的分配还能被查到。范围是 gsb/batch58-go-game-render-04 的 skin_palette_allocator.go，包名 task，核心类型 SkinPaletteAllocator，负责每帧骨骼槽位的分配、共享与上传计量。

公开接口：
NewSkinPaletteAllocator(cfg PaletteConfig) *SkinPaletteAllocator
Config() PaletteConfig
BeginFrame(frame int) error
Allocate(req DrawRequest) (PaletteAllocation, error)
EndFrame() (FrameStats, error)
FrameNumber() int
UsedSlots() int
Writes() int
Allocation(drawID string) (PaletteAllocation, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 帧号从 1 开始且每次只能加一，重复开始帧返回 ErrFrameActive，零号或跳号返回 ErrFrameOrder。
2. 未开始帧或已结束帧分配返回 ErrFrameNotActive；结束一个未开始的帧同样返回 ErrFrameNotActive；开始帧之前的所有查询都只返回空状态。
3. 绘制标识非空且骨骼列表非空，否则返回 ErrInvalidDraw；同一帧重复绘制标识返回 ErrDrawExists。
4. 单次绘制的不同骨骼数受配置上限约束，超过返回 ErrDrawTooLarge；同一绘制里重复出现的骨骼只占一个槽位、只计一次上传。
5. 完全相同的骨骼序列，顺序与内容都一致时共享同一连续区间；共享不占新槽位，也不增加上传计数；共享关系只在当前帧内有效，绘制标识仍然各自保留。
6. 顺序不同或集合不同的绘制分配新的连续区间，起点等于当前已用槽位；剩余槽位不足返回 ErrPaletteFull。
7. 本帧上传计数受配置预算约束，新增分配的不同骨骼全部计入，超过预算返回 ErrWriteBudget，并且不产生分配。
8. 分配失败不改变已用槽位、上传计数与已有分配；失败查询不留下占位，被拒绝的绘制不会出现在按标识查询的结果里。
9. 结束帧返回帧号、已用槽位、上传计数、分配数与共享数，并释放全部槽位；下一帧从零开始。
10. 换帧后共享关系全部失效，不跨帧复用槽位，也不继承上传计数。
11. 快照保存帧号、是否进行中、已用槽位、上传计数与全部绘制分配；帧中途恢复后继续分配必须接在已用槽位之后，且不重复上传已有骨骼。
12. 恢复损坏或超出配置的载荷返回 ErrBadSnapshot 且现有帧状态不变；帧序与时间只由调用方推进，不读系统时钟；恢复成功后帧号、已用槽位与上传计数必须和保存时逐项一致。

硬约束：帧号严格递增、分配顺序固定（确定性/帧序）；槽位与上传各有上限（上限/预算）；同一帧的分配在锁内完成（并发/原子）；快照可在帧中途保存并恢复（快照/恢复）。

交付时给出同一骨骼序列在两个绘制间的共享区间、一次超预算分配的拒绝结果，以及帧结束前后的已用槽位与上传计数。验收以两个绘制间的共享区间、超预算拒绝与帧末槽位计数为准。

## 运行方式

```bash
go test ./...
```
