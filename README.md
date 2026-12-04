# batch58-go-game-render-08

模块路径：`gsb/batch58-go-game-render-08`
包名：`task`
实现文件：`oit_layer_budget.go`
用例目录：`tests/`

## 题面

半透明物体在不同像素上出现层序抖动：同一深度的片元在两帧之间交换先后，画面边缘闪烁；帧预算被撑爆后，部分像素已经被新片元改写，导致该帧既不是新画面也不是旧画面。这类画面只在同一帧内混合大量半透明特效时出现，低端设备上尤其明显，排查时发现层序、上限和封帧提交三者没有统一口径。范围是 gsb/batch58-go-game-render-08 的 oit_layer_budget.go，核心类型是 OitLayerBudget，负责帧内片元暂存、每像素半透明层裁剪、封帧提交与快照恢复。公开接口如下：

NewOitLayerBudget(cfg OitConfig) *OitLayerBudget
Config() OitConfig
BeginFrame(frameID uint64) error
Submit(f Fragment) error
SealFrame() (FrameStats, error)
AbortFrame() int
Resolve(x, y int) (PixelResult, bool)
PixelCount() int
FrameOpen() bool
Stats() OitStats
Snapshot() ([]byte, error)
Restore(data []byte) error
Reset()

OitConfig 含 MaxLayersPerPixel、MaxFragmentsPerFrame、Width、Height；Fragment 含 FrameID、Seq、X、Y、Depth、Color；PixelLayer 含 Depth、Seq、Color、Merged；PixelResult 含 X、Y、Layers、Overflow；FrameStats 含 FrameID、Accepted、Aborted、OverflowPixels；OitStats 含 FramesSealed、FramesAborted、FragmentsAccepted、FragmentsMerged。

行为与边界：
1. BeginFrame 校验四个配置项均为正数，否则返回 ErrBadConfig；同时只允许一个未封帧，重复打开返回 ErrFrameOpen。
2. 帧号必须严格大于最近一次成功封帧的帧号，否则返回 ErrFrameOrder；中止的帧号不推进该水位。
3. Submit 必须有打开帧且 FrameID 一致，分别返回 ErrNoOpenFrame 与 ErrFrameMismatch；X、Y 必须落在 Width、Height 内，否则 ErrOutOfBounds。
4. Depth 必须有限且不小于零，Color 四个分量必须有限且落在零到一，Seq 必须大于零，否则 ErrBadFragment 且不占用帧预算。
5. 单帧提交数超过 MaxFragmentsPerFrame 时，帧被标记超限：该次返回 ErrFrameBudget，之后 Submit 返回 ErrFrameAborted，SealFrame 返回 ErrFrameBudget，并且整帧不写入任何像素。
6. 每像素最多保留 MaxLayersPerPixel 条精确层；更远的层折叠成一条 Merged 记录，排在所有精确层之后，不计入精确层数量。
7. 层按 Depth 升序排列，Depth 相同按 Seq 升序；封帧后 Resolve 重复调用必须给出相同顺序。
8. 同一像素重复提交相同 Seq 时只保留先到的一条，重复提交不增加 Accepted，也不产生新层。
9. 跨帧累加时上限仍然生效，旧帧较远的层可以被新帧较近的层挤入合并记录；Overflow 记录本像素被合并的层数；AbortFrame 丢弃暂存并返回丢弃条数，没有打开帧时返回零。
10. 快照必须包含配置、已封帧像素、当前未封帧的暂存片元与帧号，恢复后可以继续 Submit 并封帧。
11. 合并层的颜色按参与合并层的 alpha 加权平均，而不是取首层、末层或固定常量。
12. Reset 清空所有帧、像素与统计但保留配置；Restore 遇到损坏内容、未知版本、越界坐标或超限层数返回 ErrBadSnapshot，且保持原有状态不变。

硬约束：封帧提交是原子的，帧预算超限不能留下半帧；层序由深度与序号共同确定，重复执行结果一致；每像素精确层数与单帧片元数都有硬上限；快照与恢复必须覆盖未封帧暂存。任何一条片元校验失败都不能污染已提交的像素；同一帧重复封帧、跨帧复用旧帧号、以及帧内提交与快照交错执行都必须有确定结果。并发 Submit、BeginFrame 与 Snapshot 需要互斥。

验收：交回 oit_layer_budget.go 的实现与说明，保证既有验证程序全部通过，不得修改、跳过或按固定输入写死；只做本地实现，只依赖标准库。同时说明层合并、帧预算和快照恢复的边界处理方式，便于复核。

## 运行方式

```bash
go test ./...
```
