# batch58-go-safety-net-03

模块路径：`gsb/batch58-go-safety-net-03`
包名：`task`
实现文件：`acme_order_broker.go`
用例目录：`tests/`

## 题面

证书续期订单在授权尚未全部通过时就进入了可签发状态，最终证书缺少一个域名；同一订单的两次签发请求各自拿到了一张证书，账户的防重放值也被重复使用。请在模块 `gsb/batch58-go-safety-net-03` 的文件 `acme_order_broker.go` 中实现包名 `task`、核心类型 `AcmeOrderBroker` 的订单代理，负责一次性 nonce、按标识生成授权、挑战推进、定稿签发与订单到期。

公开接口：`NewAcmeOrderBroker(cfg BrokerConfig) *AcmeOrderBroker`、`Config() BrokerConfig`、`SetNow(now time.Time)`、`IssueNonce(accountID string) (Nonce, error)`、`NewOrder(req NewOrderRequest) (Order, error)`、`GetOrder(orderID string) (Order, bool)`、`GetAuthorization(authzID string) (Authorization, bool)`、`CompleteChallenge(authzID string, challengeType string) (Authorization, error)`、`Finalize(orderID string, csrDigest string) (Certificate, error)`、`GetCertificate(orderID string) (Certificate, bool)`、`PendingOrders(accountID string) int`、`SweepExpired() int`、`Stats() BrokerStats`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`。

行为与边界：
1. 账户标识非空才能签发防重放值；每个账户未使用且未到期的值达到上限返回 `ErrNonceLimit`，不驱逐已有值。
2. 防重放值绑定账户与到期时刻；使用未知值返回 `ErrNonceUnknown`，跨账户使用返回 `ErrNonceAccount`，已使用返回 `ErrNonceUsed`，到期返回 `ErrNonceExpired`。
3. 订单请求的账户、订单键、防重放值必须非空，标识集合数量在一到配置上限之间，标识去空白、转小写、不得重复；非法返回 `ErrInvalidOrder` 或 `ErrInvalidIdentifiers`；规范化在创建授权之前完成。
4. 同一账户同一订单键重复提交返回原订单，不创建新订单、不消耗新的防重放值；订单键只在账户内唯一。
5. 防重放值只在订单创建成功时消费；校验失败或超出待处理上限都不消费，可在修正后再次提交；被拒绝的请求不留下任何订单或授权记录。
6. 每个标识生成一条待处理授权并绑定所属订单；订单初始为 pending，授权全部有效后转为 ready。
7. 挑战类型只允许配置白名单；未知授权返回 `ErrAuthzNotFound`，重复完成已有效授权返回 `ErrAuthzAlreadyValid`。
8. 只有 ready 订单可以定稿；未 ready 返回 `ErrOrderNotReady`，订单到期返回 `ErrOrderExpired`，定稿摘要为空返回 `ErrInvalidCsr`。
9. 定稿把订单转为 valid 并只生成一张证书；同一订单再次定稿返回同一张证书并带 `ErrOrderAlreadyValid`，并发定稿只有一个成功；证书编号按订单分配，重复定稿返回同一编号。
10. 订单到期清扫把 pending、ready、processing 转为 expired 并返回条数；valid、invalid、expired 不重复计数。
11. 账户待处理订单只统计 pending、ready、processing；达到上限拒绝新订单，valid 与 expired 不占名额；过期订单仍可查询但不能定稿。
12. 快照保存防重放值、订单、授权、证书与两个序号；恢复后已使用值仍不可用、授权进度与证书结论保持；损坏或空快照返回 `ErrBadSnapshot` 且状态不变。

硬约束：防重放值消费与定稿签发必须在同一步内完成，并发只允许一个胜者（并发/原子）；同一订单键与同一订单的重复提交保持幂等（幂等/顺序）；未用 nonce、待处理订单与标识数量受上限约束（上限/预算）；快照恢复保留 nonce 使用状态、授权进度与证书结论（快照/恢复）。

验收：交付时并排给出同一 nonce 两次下单的结论，以及同一 ready 订单两次定稿拿到的证书编号；再给出一个授权未全部通过时定稿被拒绝的结论。验收以同一 nonce 两次下单、同一订单两次定稿的结论为准。

## 运行方式

```bash
go test ./...
```
