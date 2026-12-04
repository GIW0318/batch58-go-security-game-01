# batch58-go-safety-net-10

模块路径：`gsb/batch58-go-safety-net-10`
包名：`task`
实现文件：`staple_freshness_arbiter.go`
用例目录：`tests/`

## 题面

﻿证书链评估时，同一张证书存在多份装订，服务端却选中了较旧的一份；装订者未获签发者授权仍被采信；配置为必须装订的证书缺少装订时被直接放行。请实现 `gsb/batch58-go-safety-net-10` 的文件 `staple_freshness_arbiter.go`，包 `task`，核心类型 `StapleFreshnessArbiter`：按证书与序列号保存装订，逐证书选取当前步内最新且装订者已授权的一份，再对整条链给出允许或拒绝结论。

公开接口：
NewStapleFreshnessArbiter(cfg Config) *StapleFreshnessArbiter
Config() Config
SetTick(tick uint64) error
CurrentTick() uint64
SubmitStaple(st Staple) (StapleView, error)
EvaluateChain(req ChainRequest) (ChainVerdict, error)
Staples(certFingerprint, serial string) ([]StapleView, bool)
PurgeExpired() int
Stats() ArbiterStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置包含每证书装订上限、证书链最大长度、允许的时钟偏移步数与全局是否要求装订；上限非正返回 ErrInvalidConfig。
2. SubmitStaple 要求证书指纹、序列号、装订者标识非空，状态只能是 good、revoked、unknown，到期步必须大于生效步；否则返回 ErrInvalidStaple。
3. 同一证书与序列号下，同一装订者的再次提交执行替换，不占新名额；新增装订者超过每证书上限返回 ErrStapleLimit。
4. 装订的键由证书指纹、序列号与装订者标识共同确定；不同序列号之间互不影响，查询某证书实例时不得混入其他序列号。
5. EvaluateChain 要求叶证书指纹与信任锚标识非空，中间证书指纹非空；否则返回 ErrInvalidChain。链上证书数超过最大长度返回 ErrChainTooLong。
6. 对链上每一张证书，只有装订者已授权、生效步不晚于当前步加偏移、到期步晚于当前步的装订才参与选择；已过期或过于超前的装订被忽略。
7. 多份可用装订按生效步取最大；生效步相同时按装订者标识字典序取最小的一份，保证同样输入得到同样选择。
8. 选中装订为 revoked 时整链拒绝，原因为 revoked；为 unknown 时整链拒绝，原因为 unknown；为 good 时继续评估下一张证书。
9. 某张证书没有可用装订时，该证书标记为必须装订或全局要求装订则整链拒绝，原因为 staple-missing；否则允许继续，且该证书不计入已用装订。
10. 整链允许时原因为 ok，并按链顺序返回每张证书实际选中的装订；任一处拒绝时返回已选中的前缀，不返回后续证书的装订。
11. PurgeExpired 删除到期步不晚于当前步的装订并返回数量；清理只影响装订表，不改变逻辑步。
12. 快照覆盖配置、逻辑步与全部装订；恢复后查询与评估结果一致，过期装订仍按当前步判定为过期，不参与选择。损坏载荷返回 ErrBadSnapshot 且现有装订不变。

硬约束：每证书装订数与证书链长度都有上限（上限/预算）；同一证书多份装订的选择按生效步与装订者标识确定（确定性/顺序）；提交、清理与链评估在同一临界区内保持一致（并发/原子）；快照整体恢复且逻辑步不回退（快照/恢复）。

交付时给出同一证书两份装订被选中者、must-staple 证书缺装订与过期装订两种拒绝结论，以及清理前后同一条链的评估原因。

## 运行方式

```bash
go test ./...
```
