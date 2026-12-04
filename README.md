# batch58-go-game-render-02

模块路径：`gsb/batch58-go-game-render-02`
包名：`task`
实现文件：`taa_sample_scheduler.go`
用例目录：`tests/`

## 题面

开启时域抗锯齿后，转动镜头时会拖出上一帧的残影：镜头切到新视角后，历史样本仍在参与累积，画面要过几帧才恢复；同一个视图在同一帧被重复请求时，累积深度还会多加一次，导致抖动偏移错位。请在模块 `gsb/batch58-go-game-render-02` 的文件 `taa_sample_scheduler.go` 中实现包名 `task`、核心类型 `TaaSampleScheduler` 的样本调度器，按视图维护历史代际、累积深度和帧序号，并给出确定性的抖动偏移。

公开接口：`NewTaaSampleScheduler(cfg SchedulerConfig) *TaaSampleScheduler`、`Config() SchedulerConfig`、`RegisterView(viewID string, width, height int) error`、`UnregisterView(viewID string) bool`、`ResizeView(viewID string, width, height int) error`、`RequestSample(viewID string, frame uint64) (SampleResult, error)`、`Invalidate(viewID string, reason string) error`、`HistoryDepth(viewID string) int`、`Generation(viewID string) uint64`、`ViewCount() int`、`Stats(viewID string) (ViewStats, bool)`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`。

行为与边界：
1. 视图标识、宽、高必须有效；标识全库唯一，重复登记返回 `ErrViewExists`；视图总数达到配置上限时新登记返回 `ErrViewLimit`，注销后可释放名额。
2. 每个视图维护独立的累积深度、最后帧号和历史代际；登记成功时代际从 1 起算。
3. 新帧请求按配置的抖动表顺序取偏移，首次样本序号为 0、累积深度为 1；后续每次接受新帧只前进一个样本。帧号允许跳跃，跳跃只记一个新样本，不按差值补算；抖动表用尽后保持最后一个偏移，累积深度仍继续增长到上限。
4. 同一帧被重复请求时原样返回上一次的样本结果，不增加累积深度、不增加请求计数，也不改变最后帧号。
5. 帧号小于最后帧号返回 `ErrFrameOrder`；未知视图的请求、失效和统计分别返回 `ErrViewNotFound` 或查不到。
6. `camera_cut` 与 `history_reset` 两种失效原因会把累积深度清零并把代际加一；其他原因返回 `ErrInvalidReason`，且不改变任何状态。
7. 失效后同一帧再次请求按帧序拒绝，必须使用更晚的帧；新样本的序号从 0 重新开始并使用抖动表第一项。
8. 分辨率变更只在宽或高实际变化时失效历史；尺寸相同不失效、不增加代际；非法尺寸返回 `ErrInvalidView`。
9. 注销视图会丢弃它全部历史；再次注销返回 false。注销后以同一标识重新登记按全新视图处理，代际从 1 起算，不继承旧历史。
10. 视图之间互不影响：推进或失效一个视图不得改变另一个视图的深度、帧号或代际。
11. 快照保存全部视图的尺寸、代际、累积深度、最后帧、样本结果和计数；恢复是整体替换，恢复后同一帧的重复请求仍返回缓存样本，后续帧继续推进。
12. 损坏或空快照返回 `ErrBadSnapshot`，现有视图与历史保持不变。

硬约束：同一帧的重复请求与并发请求必须在同一步内只产生一个样本（并发/原子）；每个视图的累积样本数受配置上限约束（上限/预算）；快照按代际与绝对帧号整体恢复，已失效的历史不得复活（快照/恢复）。

验收：交付时并排给出同一视图连续两帧的样本序号与抖动偏移，以及镜头切换前后代际与累积深度的对照；再给出并发重复请求同一帧后累积深度仍为一的结果。验收以同一视图连续两帧的样本序号与并发重复请求后的累积深度为准。

## 运行方式

```bash
go test ./...
```
