# batch58-go-game-render-06

模块路径：`gsb/batch58-go-game-render-06`
包名：`task`
实现文件：`lightmap_atlas_packer.go`
用例目录：`tests/`

## 题面

烘焙后的场景在拼接处出现黑色接缝：两张相邻光照贴图的预留边距被下一张图块覆盖；优先级更高的图块没有先落位，大图被挤到第二页；页面预算用尽时，前面的图块已经写入，留下半套图集和无法解释的页号跳跃。现有实现按调用顺序直接累加坐标，既没有预留边距，也没有整批回退。需要把图块排序、页内货架排列与页面预算收敛为确定性打包。范围是 gsb/batch58-go-game-render-06 的 lightmap_atlas_packer.go，包名 task，核心类型 LightmapAtlasPacker，负责图块登记、页面分配、放置查询与图集快照。

公开接口：
NewLightmapAtlasPacker(cfg AtlasConfig) (*LightmapAtlasPacker, error)
Config() AtlasConfig
PackAll(charts []ChartRequest) ([]Placement, error)
Placement(chartID string) (Placement, bool)
PageCount() int
PageUsage(page int) (PageUsage, error)
ChartCount() int
Verify() error
DirtyPages(sinceRevision int) []int
Clear()
Stats() PackStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求页尺寸大于零、边距不小于零、页预算大于零，且页尺寸严格大于两倍边距，否则返回 ErrInvalidConfig。
2. PackAll 先校验整批图块：标识非空、宽高大于零、修订号不小于零，任一不满足返回 ErrInvalidChart；标识重复返回 ErrChartExists；图块的预留尺寸（宽高各加两倍边距）超过页尺寸返回 ErrChartTooLarge；整批要么全部落位，要么保持调用前状态。
3. 图块按优先级降序、高度降序、宽度降序、标识升序排列；返回的放置切片顺序与放置顺序一致。
4. 每个图块占用“内容宽高各加两倍边距”的预留矩形，内容坐标等于预留坐标加边距；页内按货架排列：先尝试已有货架，货架放不下时在页底新开一行，整页放不下才开新页。
5. 页号从 0 开始连续编号；需要新页但已达到页预算时返回 ErrPageBudget，并且不得留下部分页面或部分放置。
6. PackAll 传入空集合时清空现有图集并返回空切片，页数与图块数都归零。
7. Placement 按标识返回放置副本，未知标识返回 false；ChartCount 返回已放置图块数。
8. PageUsage 对越界页返回 ErrUnknownPage；合法页返回页号、图块数与已用预留面积，预留面积按含边距的矩形累计。
9. Verify 检查每个放置的边界与预留矩形两两不重叠，损坏时返回 ErrAtlasCorrupt，正常返回 nil。
10. Clear 丢弃全部页面与放置，之后页号从 0 重新开始；DirtyPages 只返回含有修订号大于给定值的图块的页，按页码升序且同一页只出现一次。
11. 快照包含配置与全部放置；恢复后放置、页数、图块数与 Verify 结果一致；损坏、配置非法或互相重叠的载荷返回 ErrBadSnapshot 且现有状态不变。
12. PackAll 必须整批原子：并发调用时最终状态只能完整对应某一次调用的图块集合，不允许两次调用的放置混在一起。

硬约束：整批落位与并发调用必须原子（并发/原子）；页预算与每页预留矩形必须同时生效（上限/预算）；相同图块集合必须得到相同放置（确定性）；快照恢复不得保留半套页面（快照/恢复）。

交付时给出两张同优先级但高度不同的图块的落位顺序，以及页预算耗尽前后的页数与放置；随包测试全部通过，不得修改测试、跳过或按固定输入写死；只做本地实现，仅依赖标准库。

## 运行方式

```bash
go test ./...
```
