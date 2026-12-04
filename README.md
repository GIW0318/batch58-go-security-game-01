# batch58-go-game-render-05

模块路径：`gsb/batch58-go-game-render-05`
包名：`task`
实现文件：`clustered_light_builder.go`
用例目录：`tests/`

## 题面

相机切换后部分物体丢失光照：同一簇内按登记顺序取光，后登记的高优先级光源把先登记的挤掉；全局归属预算耗尽时已经写入的簇被回滚，前段画面一起变暗；光源恰好落在簇边界时只进入一侧，边界另一侧出现暗带。请在模块 gsb/batch58-go-game-render-05 的文件 clustered_light_builder.go 中实现包名 task、核心类型 ClusteredLightBuilder 的分簇光源归属构建器：逐帧登记球形光源、按簇上限与全局预算生成稳定归属表。

公开接口：
NewClusteredLightBuilder(cfg ClusterConfig) *ClusteredLightBuilder
Config() ClusterConfig
BeginFrame(frame uint64) error
AddLight(light Light) error
Build() (BuildStats, error)
ClusterLights(x, y, z int) []string
LightCount() int
OverflowClusters() int
Stats() BuildStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求三轴网格数、单簇上限、每帧归属预算与单元尺寸均为正；配置不合法时 BeginFrame 返回 ErrInvalidConfig。
2. 帧号必须严格大于上一帧，重复或回退返回 ErrInvalidFrame；开始新帧清空上一帧的光源与归属；未开始帧时登记光源或构建返回 ErrNoFrame。
3. 光源登记先校验标识非空、半径为正、强度非负、优先级非负，任一不合法返回 ErrInvalidLight；同一帧同一标识重复登记按后者替换且光源计数不增加。
4. 球形光源按闭区间映射到相交簇：球心加减半径覆盖的单元区间全部登记，球与单元边界相切时两侧都登记；完全在网格外的光源不参与。
5. 光源部分越界时只登记与网格相交的簇，不因球心在网格外整体丢弃。
6. 构建按簇坐标 x、y、z 下标升序的固定顺序遍历，每个簇按优先级降序、强度降序、标识升序取前 MaxLightsPerCell 盏；超出上限的簇计入溢出簇数，被挤掉的归属计入丢弃数。
7. ClusterLights 返回该簇保留光源标识的升序副本；越界坐标返回空结果；未构建或已开始新帧的簇返回空。
8. 每帧归属总数受 MaxAssignments 限制；达到预算后停止新增，已写入的簇保持原结果不回滚，统计标记预算耗尽。
9. 同一帧内光源登记顺序不影响结果；相同优先级、强度与标识的重复登记按一次计算。
10. Stats 返回最近一次完成构建的帧号、光源数、簇数、归属数、溢出簇数、丢弃数与预算标记；开始新帧后统计清零。
11. 快照保存帧号、光源、归属与统计，恢复后可继续以更大的帧号开始新帧；损坏载荷返回 ErrBadSnapshot 且现有归属不变。
12. 所有登记与构建在同一锁内完成，构建期间的并发登记要么进入本帧要么等待下一帧，不得产生半个归属表。

边界与预算之外还有四条约束：同帧构建结果与光源登记顺序无关，帧号严格递增（确定性/帧序）；单簇上限与每帧归属预算同时生效（上限/预算）；快照恢复保持帧号与归属表（快照/恢复）；登记与构建在同一锁内完成（并发/原子）。结果请落在正序与逆序登记的簇内容对照、预算耗尽后已归属簇保持的记录，以及边界相切光源进入相邻两簇的坐标上；帧数据不得写死，测试文件不动。

## 运行方式

```bash
go test ./...
```
