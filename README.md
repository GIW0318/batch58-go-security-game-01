# batch58-go-game-dev-04

模块路径：`gsb/batch58-go-game-dev-04`
包名：`task`
实现文件：`loadout_swap_arbiter.go`
用例目录：`tests/`

## 题面

玩家在换装时偶尔出现装备凭空消失：主手从装备栏消失，新武器却没穿上；双手武器换上后副手还留着盾牌；背包已满时卸下头盔，头盔直接不见了。这些现象都发生在一次换装只完成一半的时候；排查还看到同一件装备同时出现在槽位与背包，或者两边都找不到。范围是 gsb/batch58-go-game-dev-04 的 loadout_swap_arbiter.go，包名 task，核心类型 LoadoutSwapArbiter，负责装备栏槽位、背包物品与物品目录之间的原子换装。

公开接口：
NewLoadoutSwapArbiter(cfg LoadoutConfig) *LoadoutSwapArbiter
Config() LoadoutConfig
RegisterItem(item Item) error
AddToBackpack(itemID string) error
Equip(itemID string) (SwapResult, error)
Unequip(slot string) (SwapResult, error)
Equipped(slot string) (Item, bool)
InBackpack(itemID string) bool
EquippedWeight() int
Stats() LoadoutStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 物品标识非空、槽位只接受主手、副手、头部与身体，双手只允许主手，重量与属性不得为负，否则返回 ErrInvalidItem；重复注册返回 ErrItemExists。
2. 放入背包要求物品已注册且不在背包或装备栏，背包达到槽位上限返回 ErrBackpackFull，重复返回 ErrItemExists，已装备返回 ErrItemEquipped。
3. 装备要求物品在背包且未装备；已装备返回 ErrAlreadyEquipped，不在背包返回 ErrItemNotInBackpack。装备请求只接受背包中的那一件，不能用目录里的定义直接穿上。
4. 装备到已占用槽位时，原物品回到背包；背包放不下被替换物品时整次换装拒绝，槽位与背包都不变。
5. 双手主手装备时副手必须为空或连带卸下；副手与旧主手放不回背包时整次拒绝，两个槽位与背包都保持原样。
6. 主手为双手武器时，单独装备副手返回 ErrOffHandConflict，不得自动卸下主手。
7. 装备负载按换装完成后的全部已装备物品求和，超过上限返回 ErrLoadLimit，恰好等于上限允许。
8. 卸下要求槽位有物品且背包有位置，否则返回 ErrSlotEmpty 或 ErrBackpackFull，失败不改变任何槽位。
9. 属性合计只统计已装备物品的力量与护甲，背包物品不计入；换下的物品立即从合计中移除，两件同槽物品替换后合计只反映新装备。
10. 快照保存物品目录、背包与四个槽位；恢复时按目标实例的背包上限与装备负载上限重新校验，不兼容返回 ErrBadSnapshot 且目标实例不变。
11. 换装提交必须原子；并发装备同一物品只有一个成功，其余得到物品不在背包或已经装备。失败的一侧必须回滚到请求进入前的状态。
12. 放入背包、装备与卸下都要在锁内完成；任何失败路径都不得留下只改动一半的背包或槽位。

硬约束：换装全量预检后一次提交（并发/原子）；背包槽位与装备负载两个上限同时生效（上限/预算）；快照恢复按目标配置重校验（快照/恢复）。任何一步校验失败都不能部分写入。

交付时给出一次替换换装的位移清单、换装前后的装备负载，以及双手武器连带副手时的背包槽位变化。验收以换装位移清单、装备负载与副手连带后的背包槽位变化为准。

## 运行方式

```bash
go test ./...
```
