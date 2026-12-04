# batch58-go-game-dev-15

模块路径：`gsb/batch58-go-game-dev-15`
包名：`task`
实现文件：`auction_escrow_ledger.go`
用例目录：`tests/`

## 题面


同一玩家把出价从一百抬到一百五，占用却累加成了二百五；临近截止的出价把截止帧不断往后推，拍卖整晚没有结束；同一笔成交被重复结算后，赢家的占用被扣了两次。排查发现抬价时没有先释放旧占用，延长没有次数预算，结算也没有把结论写成终态。请在模块 `gsb/batch58-go-game-dev-15` 的文件 `auction_escrow_ledger.go` 中实现包名 `task`、核心类型 `AuctionEscrowLedger` 的拍卖托管账本：出价按新价全额占用并替换旧占用，临近截止只在延长预算内顺延，结算只捕获一次赢家占用。

公开接口：
NewAuctionEscrowLedger(cfg AuctionConfig) *AuctionEscrowLedger
Config() AuctionConfig
Frame() int64
AdvanceTo(frame int64) error
List(req ListingRequest) (AuctionView, error)
Bid(auctionID, bidderID string, amount int64, requestID string) (BidReceipt, error)
Cancel(auctionID, sellerID string) (AuctionResult, error)
Settle(auctionID string) (AuctionResult, error)
SettleDue() int
Lookup(auctionID string) (AuctionView, bool)
Held(bidderID string) int64
OpenCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 拍卖标识、卖家标识、物品标识为空，或起拍价、加价幅度、持续帧数小于一，登记返回 ErrInvalidListing；同一标识重复登记返回 ErrAuctionExists；卖家进行中的拍卖达到配置上限返回 ErrSellerBudget。
2. 登记成功状态为进行中，截止帧等于当前帧加持续帧数，最高出价与赢家为空；查询返回副本。
3. 出价先校验拍卖存在、标识与金额、状态与截止帧：不存在、空买家或空请求标识、金额非正、已成交、未成交或已取消、当前帧到达或超过截止帧都拒绝，且不产生占用。
4. 卖家不能对自己的拍卖出价；首笔出价不得低于起拍价，后续出价不得低于当前最高价加最小加价幅度。
5. 出价成功时先释放上一最高出价的占用，再按本次金额全额占用；同一买家抬价按新价替换自己的旧占用，不累加。
6. 每个买家同时占用的总额不得超过配置上限；抬价替换时按“现有占用减旧占用加新金额”判断，超出返回 ErrHoldBudget 且旧占用不变。
7. 同一请求标识在同一拍卖内重复提交返回首次回执并标记为重复，不重复占用；同一标识换金额或换买家提交返回 ErrRequestConflict。
8. 当前帧落在截止帧前的延长窗口内，且延长次数未达上限时，截止帧顺延一个配置的延长帧数并记录一次；超过次数上限后不再顺延。
9. 撤销只允许卖家在无人出价时执行；非卖家返回 ErrSellerMismatch，已有出价返回 ErrBidExists，非进行中返回 ErrAuctionClosed。
10. 结算要求在截止帧或之后进行，未到截止帧返回 ErrAuctionOpen；无人出价返回未成交且不扣占用，有赢家则把其占用转为成交款并清空占用。
11. 结算与撤销结论是终态，重复结算返回同一结论且不重复扣款；统一结算到期拍卖返回本次结算的数量。
12. 快照覆盖当前帧、全部拍卖、占用总额与请求标识回执；恢复是整体替换，损坏或空载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：出价校验、旧占用释放与新占用写入在同一步完成，同一拍卖并发出价只有一个胜者（并发/原子）；买家占用与卖家进行中拍卖各有上限，延长次数有预算（上限/预算）；同一请求标识重复提交按首次回执幂等返回，结算不可重复扣款（幂等/顺序）；截止帧只在当前帧推进与延长预算内变化，不读系统时钟（确定性/帧序）。交付时给出抬价前后的占用、临近截止顺延后的截止帧，以及重复结算前后的占用与结论。


## 运行方式

```bash
go test ./...
```
