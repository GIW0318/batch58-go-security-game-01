# batch58-go-game-dev-19

模块路径：`gsb/batch58-go-game-dev-19`
包名：`task`
实现文件：`loadout_swap_ledger.go`
用例目录：`tests/`

## 题面

换装界面里玩家把背包中的备用武器与已装备武器互换，结果两件武器同时显示在装备栏，背包里也各留了一份；再点一次又把其中一件复制出来，负重凭空增加。另一个账号在背包格位刚好占满时交换失败，装备栏却换成了新武器，旧武器留在原处；两件套效果还把背包里的同套部件算了进去。范围是模块 `gsb/batch58-go-game-dev-19` 的文件 `loadout_swap_ledger.go`，包名 `task`，核心类型 `LoadoutSwapLedger`，负责物品登记、授予、装备、卸下、交换、套装效果和快照恢复。

公开接口：
NewLoadoutSwapLedger(cfg LedgerConfig) *LoadoutSwapLedger
Config() LedgerConfig
RegisterItem(def ItemDef) error
RegisterSet(rule SetRule) error
GrantItem(playerID, itemID string) error
Equip(playerID, itemID string) error
Unequip(playerID, slot string) error
Swap(req SwapRequest) (SwapReceipt, error)
Loadout(playerID string) (LoadoutView, error)
Holding(playerID, itemID string) (string, bool)
ActiveEffects(playerID string) ([]string, error)
ItemCount() int
ReceiptCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 物品登记要求物品、归属玩家、槽位标识非空，重量不小于零；重复返回 ErrItemExists；登记总数达到上限返回 ErrItemLimit。套装规则要求套装标识、效果非空且件数大于零，同一套装同件数重复返回 ErrSetRuleExists，规则总数达到上限返回 ErrSetRuleLimit。
2. 授予只接受归属玩家本人，未知物品返回 ErrItemNotFound，归属不符返回 ErrOwnerMismatch，已持有返回 ErrItemHeld；授予先校验背包格位与总负重，背包已满返回 ErrBagFull，负重超出返回 ErrWeightBudget，失败不得留下部分状态。
3. 装备只接受本人在背包中的物品；不在背包返回 ErrNotHeld；目标槽位已有物品返回 ErrSlotOccupied；成功后物品离开背包进入其登记槽位，总负重不变。
4. 卸下按槽位取物，槽位为空返回 ErrNotEquipped；背包格位已满返回 ErrBagFull 且物品留在槽位；成功回到背包。
5. 交换一次只允许背包物品与装备物品配对：两件都在背包或都在装备栏返回 ErrInvalidMove；背包物品的槽位必须等于装备物品所在槽位，否则返回 ErrSlotMismatch。
6. 交换成功后背包物品进入槽位、装备物品回到背包，背包件数与总负重不变；任何校验失败都不得移动物品，也不得留下收据。
7. 交换按玩家与请求号幂等：相同请求号、相同两件物品重放返回原收据且不再移动；相同请求号但两件物品不同返回 ErrRequestConflict 且状态不变。
8. 每个玩家的收据只保留最近若干条，超过上限时最早收据被丢弃；被丢弃的请求号再提交按新请求处理，不与历史收据比较。
9. 套装效果只统计已装备部件，按套装标识聚合；装备件数达到规则件数即生效，卸下后低于件数立即失效；背包中的同套部件不计入。
10. 多个套装同时生效时，效果按套装标识、件数阈值、效果文本稳定排序，不依赖登记顺序；负载视图返回排序后的背包、槽位副本、总负重、格位与当前效果。
11. 授予、装备、卸下、交换与收据写入必须在同一临界区完成；同一物品被并发装备只能有一个成功，另一个按不在背包或槽位已占拒绝，不允许同一物品同时出现在背包与槽位。
12. 快照包含物品定义、各玩家背包与槽位归属、套装规则和收据；恢复后归属与收据可继续使用，重放同一请求号仍返回原收据；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：交换与收据写入原子完成（并发/原子）；相同请求号重放返回原结果（幂等/顺序）；物品数、背包格位、负重、收据与套装规则都有上限（上限/预算）；快照按归属整体恢复（快照/恢复）。

交付时给出一次成功交换前后的归属、同请求号重放与冲突的收据、背包满时卸下的结果，以及恢复后重放同一请求号的收据；所有随包检查通过，不得按固定输入写死结论。

## 运行方式

```bash
go test ./...
```
