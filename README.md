# batch58-go-game-render-10

模块路径：`gsb/batch58-go-game-render-10`
包名：`task`
实现文件：`sprite_draw_planner.go`
用例目录：`tests/`

## 题面

同一场景的绘制调用从三百多次涨到九百多次，帧时间明显抖动；排查发现精灵按提交顺序直接切批，相同纹理页的精灵被不同层的对象隔开，页切换次数翻倍，显卡大部分时间耗在等待纹理切换。把批上限调小之后又出现新问题：计划只写入了一半，上一次成功计划被覆盖，重置帧后仍被旧计划引用的页无法释放，美术在编辑器里反复调整顺序也复现不了稳定结果。范围是 gsb/batch58-go-game-render-10 的 sprite_draw_planner.go，包名 task，核心类型 SpriteDrawPlanner，负责纹理页驻留、当前帧精灵收集、按层号与深度稳定排序后的相邻合批，以及批预算裁决与失败回滚。

公开接口：NewSpriteDrawPlanner(cfg RunConfig) *SpriteDrawPlanner；Config() RunConfig；AcquirePage(page string) error；ReleasePage(page string) error；ResidentPages() []string；Submit(s Sprite) error；ResetFrame()；Plan() ([]DrawRun, error)；Runs() ([]DrawRun, bool)；Stats() RunStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 页名为空返回 ErrInvalidSprite；重复登记同一页按幂等处理，不占额外名额，也不推进任何计数。
2. 驻留页数达到 MaxResidentPages 后继续登记返回 ErrPageBudget；ResidentPages 按名称升序返回，不受登记次序影响。
3. 精灵 ID 或页名为空、混合模式不是 opaque 或 alpha、层号或深度为负时返回 ErrInvalidSprite，当前帧不增加精灵。
4. 精灵页尚未驻留返回 ErrPageMissing；同一帧精灵 ID 重复返回 ErrSpriteExists，重复提交不覆盖原精灵。
5. 当前帧精灵数达到 MaxSpritesPerFrame 后继续提交返回 ErrSpriteBudget，已提交精灵保持不变。
6. 计划先按层号升序、再按深度升序排序；层号与深度都相同的精灵按提交先后稳定排列，不得因排序实现变化而抖动。
7. 只合并排序后相邻且页与混合模式都相同的精灵，单个绘制批不超过 MaxSpritesPerRun；页或混合模式变化必须切批，不能为了减少批数跨过中间精灵。
8. 绘制批数超过 MaxRunsPerFrame 时 Plan 返回 ErrRunBudget，上一次成功计划、当前帧精灵和页驻留都保持不变，不出现半份计划。
9. 空帧执行 Plan 返回零个绘制批和 nil，不消耗任何预算，也不要求存在驻留页。
10. ResetFrame 清空当前帧精灵与计划，但保留页驻留；重置后原计划引用的页可以正常释放，不再返回 ErrPageInUse，页驻留数量只由后续释放决定。
11. 释放仍被当前帧精灵引用的页返回 ErrPageInUse；释放未驻留的页返回 ErrPageMissing；释放成功只减少驻留页，不改变已提交精灵。
12. 快照包含页驻留、当前帧精灵与上一次计划；恢复后再次 Plan 得到相同页序，损坏字节返回 ErrBadSnapshot 且原状态不变。

硬约束：排序与合批结果必须确定，不得依赖 map 遍历顺序或非稳定排序，同一提交序列每次得到同一批序；计划失败必须原子回滚到上一次成功计划；帧精灵数、单批精灵数、批数与驻留页数都有硬上限，任何超限都只能整次拒绝而不能部分生效。

验收：交回排序后的绘制批页序、预算失败后保留的旧计划与重置后的驻留页集合；本地自测全部通过；不得改变合批规则或按固定精灵名写死，只做本地实现。

## 运行方式

```bash
go test ./...
```
