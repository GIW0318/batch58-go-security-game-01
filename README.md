# batch58-go-game-render-07

模块路径：`gsb/batch58-go-game-render-07`
包名：`task`
实现文件：`scene_transform_pump.go`
用例目录：`tests/`

## 题面

一处关卡在调整节点父子关系后出现物件停在旧位置：父节点已经移动到新坐标，子节点仍按上一帧的世界位置绘制，直到整棵子树被重新解算才恢复；另一处异常是预算较小的帧只解算了一部分节点，剩余节点没有被记录，下一帧也没有继续。请在一个独立模块 gsb/batch58-go-game-render-07 的文件 scene_transform_pump.go 中，以包名 task、核心类型 SceneTransformPump 实现场景图变换推进：节点只保存局部变换，脏标记向下传播，按预算逐帧从父到子解算。

公开接口：NewSceneTransformPump(cfg PumpConfig) *SceneTransformPump；Config() PumpConfig；AddNode(id, parentID string, local LocalTransform) error；Reparent(id, newParentID string) error；SetLocal(id string, local LocalTransform) error；RemoveNode(id string) (int, error)；Update() (UpdateReport, error)；WorldOf(id string) (WorldTransform, bool)；Dirty(id string) bool；DirtyCount() int；NodeCount() int；ChildrenOf(id string) []string；Frame() int；Stats() PumpStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 场景树在构造时带一个根节点；节点标识为空返回 ErrInvalidNode，重复或等于根标识返回 ErrNodeExists；父节点不存在返回 ErrNodeNotFound。
2. 局部变换的缩放必须为正且不超过上限，四分之一圈旋转只接受零到三，坐标不能是 NaN 或无穷；任一非法返回 ErrInvalidTransform 且不建节点。
3. 节点总数达到上限后新增返回 ErrNodeBudget；根节点不能被删除、重挂或修改局部变换，违反返回 ErrRootProtected。
4. 新增节点只把自身标脏；修改局部变换把该节点与全部后代标脏，父节点与兄弟节点不受影响。
5. 重挂要求节点与新父节点都存在且新父节点不是自身或后代，节点或父节点不存在返回 ErrNodeNotFound，成环返回 ErrCycle 且树与脏集合不变；重挂成功后该子树标脏；重挂到原父节点视为空操作，不标脏也不占重算预算。
6. 删除节点连同整棵子树移除并返回删除数量；删除后该子树的标识不能再查询，子节点索引同步更新；删除一个仍脏的节点只移除其子树，不把父节点或兄弟节点标脏。
7. 每次解算先递增帧号，再按父先子后、同层按标识升序选择脏节点；父节点仍脏时子节点本轮不得解算。
8. 单次解算最多处理预算数量的节点，未处理的节点保留脏标记并累计到下一次，报告返回本次处理数量与剩余脏节点的个数；预算耗尽不回滚已解算结果。
9. 世界变换由父世界位置、父旋转与父缩放在局部变换上合成，旋转按四分之一圈取模；根节点的世界变换为单位变换；局部缩放上限只约束单节点局部缩放，父子相乘后的世界缩放不再套用这个上限。
10. 查询返回最近一次已解算的世界变换，即使节点仍脏也返回旧值并用脏标记区分新鲜度；未知节点返回未找到。
11. 快照保存树结构、局部变换、已解算世界变换、脏集合、帧号与预算余量；恢复是整体替换，恢复后的下一次解算结果与快照时一致。
12. 快照损坏返回 ErrBadSnapshot 且现有树不变；并发新增与修改局部变换后，一次预算充足的整体解算得到与串行执行一致的世界变换。

硬约束：解算顺序由树深度与节点标识确定，父节点未解算时子节点不得先行；每帧重算数量受预算限制，未完成部分跨帧延续且不回滚；节点总数与单节点局部缩放都有上限，超限按上面口径拒绝；快照按树的整体状态恢复。交付时给出一次预算不足时连续两次解算各自处理的节点与剩余脏节点，以及重挂后子树在解算前后的世界位置。

## 运行方式

```bash
go test ./...
```
