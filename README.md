# batch58-go-safety-auth-01

模块路径：`gsb/batch58-go-safety-auth-01`
包名：`task`
实现文件：`dpop_nonce_chain.go`
用例目录：`tests/`

## 题面

同一枚持有证明在有效窗口内被提交两次，服务端第二次仍然签发访问结果；调用方已经拿到新随机数后，旧随机数仍能继续通过验签；还有请求拿甲调用方的令牌配上乙调用方的密钥指纹，只因令牌编号存在就被放行。需要在模块 `gsb/batch58-go-safety-auth-01` 的文件 `dpop_nonce_chain.go` 中实现包名 `task`、核心类型 `DpopNonceChain` 的持有证明链：调用方先登记密钥指纹，再取得随机数与绑定令牌，每次请求用一次性证明推进认证凭据的代际。

公开接口：
NewDpopNonceChain(cfg DpopConfig) *DpopNonceChain
Config() DpopConfig
SetNow(now time.Time)
RegisterClient(clientID, thumbprint string) error
IssueNonce(clientID string) (NonceGrant, error)
IssueToken(req TokenRequest) (AccessToken, error)
Verify(proof DpopProof) (ProofResult, error)
RevokeToken(tokenID string) error
TokenInfo(tokenID string) (AccessToken, bool)
NonceInfo(clientID string) (NonceGrant, bool)
ReplayStats() ReplayStats
SweepExpired() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 调用方标识与密钥指纹都非空且分别唯一；重复登记返回 ErrClientExists，空值返回 ErrInvalidRequest。
2. IssueNonce 只为已登记调用方签发；每次签发让上一枚未消费随机数立即失效；返回代际从 1 开始递增，到期时刻等于当前时刻加随机数存活期；未知调用方返回 ErrUnknownClient。
3. IssueToken 要求调用方存在、指纹与登记值一致、请求方法与地址非空、存活时长为正；令牌同时绑定调用方、指纹、方法与地址；错误分别返回 ErrUnknownClient、ErrKeyMismatch、ErrInvalidRequest。
4. Verify 的输入字段必须完整，空值返回 ErrInvalidRequest；验签顺序固定为调用方存在性、令牌存在性、令牌状态、令牌归属与密钥绑定、请求绑定、证明时间窗、随机数、证明编号。
5. 令牌不存在、已撤销、已到期分别返回 ErrTokenNotFound、ErrTokenRevoked、ErrTokenExpired；到期判定在到达到期时刻即生效。
6. 证明的调用方与令牌归属不一致返回 ErrTokenMismatch；密钥指纹不一致返回 ErrKeyMismatch；方法或地址与令牌绑定不一致返回 ErrRequestMismatch；这些拒绝都不得消费随机数。
7. 证明签发时刻早于允许窗口或晚于当前时刻加时钟偏移返回 ErrProofStale；恰好落在窗口边界与偏移边界仍可接受。
8. 随机数必须与调用方当前随机数完全一致；调用方没有当前随机数返回 ErrNonceMissing，使用旧随机数或已消费随机数返回 ErrNonceStale，当前随机数到期返回 ErrNonceExpired；NonceInfo 对到期随机数返回 false。
9. 证明编号在有效窗口内全局唯一；重复编号返回 ErrProofReplay；去重表达到上限时新证明返回 ErrReplayBudget，不得淘汰已有编号。
10. 验签成功时要在同一步消费随机数、写入证明编号并签发下一枚随机数，返回结果包含下一枚随机数、新一代代际与接受时刻；失败不得改变链状态。
11. RevokeToken 对未知令牌返回 ErrTokenNotFound，对已撤销令牌返回 ErrTokenRevoked；TokenInfo 返回令牌副本，未知令牌返回 false。
12. ReplayStats 返回去重表条数、累计接受证明数与调用方数；SweepExpired 只回收已过证明窗口的编号并返回条数，重复清扫返回 0。

硬约束：随机数消费、证明编号入表与下一代签发必须在同一步完成，同一随机数的并发证明只有一个成功（并发/原子）；去重表有固定上限，满时失败关闭而不是淘汰旧编号（上限/预算）；快照要保留调用方指纹、随机数代际与绝对到期时刻、令牌绑定字段和去重表编号与到期时刻，恢复后不得重置代际或复活已消费随机数（快照/恢复）；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

请交回同一证明并发两次的胜负结果、重新签发随机数后旧证明的验签结论，以及去重表满前后的接受与清扫计数。

## 运行方式

```bash
go test ./...
```
