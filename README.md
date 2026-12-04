# batch58-go-game-dev-05

模块路径：`gsb/batch58-go-game-dev-05`
包名：`task`
实现文件：`card_zone_machine.go`
用例目录：`tests/`

## 题面

对局内连续抽牌后手牌数与牌堆数对不上：手牌已满时溢出牌被悄悄塞回牌堆，下一抽顺序整体错位；重洗把烧毁区一起洗回，已被移除的牌重新出现；同一局反复重洗没有次数上限，牌堆清空后对局无法结束。请在模块 gsb/batch58-go-game-dev-05 的文件 card_zone_machine.go 中实现包名 task、核心类型 CardZoneMachine 的牌区状态机：维护牌堆、手牌、弃牌堆与烧毁区，按种子确定性抽取并支持快照恢复。

公开接口：
NewCardZoneMachine(cfg ZoneConfig) *CardZoneMachine
Config() ZoneConfig
LoadDeck(cards []string) error
Draw(n int) ([]string, error)
Play(handIndex int) (string, error)
Discard(handIndex int) error
Mulligan(indices []int) error
Reshuffle() (int, error)
Hand() []string
PeekDeck(n int) []string
Sizes() (deck, hand, discard, burn int)
Stats() ZoneStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 装载牌组要求非空、每张牌名非空且互不重复，否则 ErrInvalidDeck；装载只能一次，重复装载 ErrDeckAlreadyLoaded；装载后按配置种子确定性洗牌，同种子同牌组得到相同抽取顺序。
2. 抽牌数量必须为正，否则 ErrInvalidCount；抽牌从牌堆顶部逐张进入手牌，Hand 返回按抽取顺序排列的副本，PeekDeck 返回牌堆顶部若干张副本。
3. 手牌达到上限后，本次请求剩余牌逐张进入烧毁区并计入烧毁计数；烧毁区已满而仍有牌需要烧毁时停止处理并返回 ErrBurnLimit，未处理的牌留在牌堆，已处理的牌不撤回。
4. 打出按手牌下标取牌，成功返回牌名并把牌移入弃牌堆；下标越界返回 ErrInvalidIndex，手牌、弃牌堆与计数都不变；取牌、移入与计数在同一原子步骤内完成。
5. 弃置与打出相似但不增加打出计数，牌同样进入弃牌堆；非法下标不得产生任何移动。
6. 起手调整只能使用一次，选中下标必须互不重复且都有效；选中牌进入弃牌堆并从牌堆补抽等量，任一非法下标整次拒绝且不消耗调整次数。
7. 重洗只在牌堆为空时把弃牌堆按种子与重洗次数确定性重排回牌堆并返回张数；牌堆非空返回 ErrDeckNotEmpty，达到重洗上限返回 ErrReshuffleLimit。
8. 牌堆为空且弃牌堆非空时抽牌返回 ErrReshuffleRequired，状态不变；牌堆与弃牌堆都为空时抽牌计入体力耗尽并返回 ErrDeckExhausted。
9. 烧毁区不参与任何重洗，重洗只处理弃牌堆，烧毁牌在整局内保持移除。
10. 四个分区的数量与抽取数、打出数、弃置数、调整数、重洗数、烧毁数、体力耗尽数都能从 Sizes 与 Stats 读取，且彼此一致。
11. 快照保存四个分区、种子游标、重洗次数、调整标记与计数，恢复后继续抽牌的顺序与未恢复时一致；损坏载荷返回 ErrBadSnapshot 且现有分区不变。

硬性要求：抽取顺序由种子与重洗次数确定，同一输入重复运行结果一致（确定性/帧序）；手牌上限、重洗次数上限与烧毁区上限同时生效（上限/预算）；快照恢复保持分区顺序与一次性标记（快照/恢复）；抽牌、打出与弃置在同一锁内完成（并发/原子）。交付物是两台同种子牌区机器的抽取对照、手牌溢出后的烧毁数、重洗前后烧毁区不变的记录；牌组不得写死，测试文件保持原样。

## 运行方式

```bash
go test ./...
```
