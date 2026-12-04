# batch58-go-game-render-09

模块路径：`gsb/batch58-go-game-render-09`
包名：`task`
实现文件：`cluster_light_assigner.go`
用例目录：`tests/`

## 题面

渲染帧里同一簇的灯光列表在两次构建之间顺序不同，低优先级灯偶尔把高优先级灯挤出列表，灯光移除后旧簇仍然引用它，导致明暗跳变与无效绘制。请实现 `gsb/batch58-go-game-render-09` 的文件 `cluster_light_assigner.go`，包 `task`，核心类型 `ClusterLightAssigner`，把球形光源按几何覆盖登记到三维聚簇栅格，并按帧号缓存构建结果。

公开接口：
NewClusterLightAssigner(cfg GridConfig) *ClusterLightAssigner
Config() GridConfig
ConfigureGrid(cfg GridConfig) error
UpsertLight(spec LightSpec) (LightView, error)
RemoveLight(id string) (bool, error)
SetTick(tick uint64) error
CurrentTick() uint64
BuildFrame() (FrameAssignments, error)
Assignments() (FrameAssignments, bool)
ClusterLightsAt(coord ClusterCoord) ([]string, error)
LightClusters(id string) ([]ClusterCoord, bool)
Stats() GridStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 栅格配置包含原点、格边长、三个方向的分格数与灯光总数上限、每簇上限；格边长非正、分格数非正或每簇上限大于总数上限时返回 ErrInvalidConfig。
2. 灯光标识非空、半径为正、坐标与半径有限、优先级非负；否则返回 ErrInvalidLight。新标识在灯光总数达到上限时返回 ErrLightLimit，已有标识的更新不占新名额。
3. UpsertLight 对同一标识执行替换，替换后旧位置不得再出现在任何簇；RemoveLight 对不存在的标识返回 false 且不报错，删除后当前帧缓存立即失效。
4. 覆盖判定按球体与簇包围盒的最近点距离计算，距离小于等于半径即覆盖；球体与簇边界恰好相切仍算覆盖。簇坐标用非负整数表示，栅格原点与格边长共同决定每个簇的包围盒。
5. 每个簇的候选灯光按优先级从高到低排序，优先级相同按标识字典序升序；排序后只保留每簇上限内的灯光，其余计入丢弃数。
6. BuildFrame 对当前帧构建一次并缓存，同一帧号内的重复构建返回内容一致的结果；SetTick 只允许前进，回退返回 ErrTickOrder。
7. 灯光增删与栅格重配必须让缓存失效，下一帧重新构建；重配后超出新分格范围的簇坐标查询返回 ErrClusterRange。
8. Assignments 只在当前帧构建完成后返回 true；ClusterLightsAt 对范围内但无灯的簇返回空列表而不是错误。
9. LightClusters 返回该灯覆盖的全部簇坐标，坐标按 Z、Y、X 升序排列；灯光被移除后查询返回 false。
10. FrameAssignments 覆盖本帧非空簇、保留的引用总数与丢弃总数；Stats 返回灯光数、非空簇数、引用数与丢弃数。
11. 快照覆盖栅格配置、当前帧号与全部灯光；恢复后灯光、配置与帧号一致，构建缓存不恢复，必须按当前帧重新构建。损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 停用的灯光不参与覆盖与排序，重新启用后按原标识回到应有的排序位置；整个构建过程不读系统时钟、不使用随机源，构建结果只由灯光集合、栅格与帧号决定。

硬约束：每簇灯光数与灯光总数都有上限，超额按优先级裁剪（上限/预算）；同一帧重复构建与相同输入必须得到相同顺序（确定性/帧序）；快照整体恢复且帧号不回退（快照/恢复）。

交付时给出同一帧两次构建的簇内灯光序列、每簇上限裁剪后的丢弃数，以及移除灯光前后同一簇的引用变化。

## 运行方式

```bash
go test ./...
```
