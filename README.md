# batch58-go-safety-net-06

模块路径：`gsb/batch58-go-safety-net-06`
包名：`task`
实现文件：`connection_id_registry.go`
用例目录：`tests/`

## 题面

一次连接迁移后，旧连接标识仍能被解析到同一连接，已经退役的标识还能继续使用；两个连接配置了相同的路由前缀，发往其中一个连接的报文被送错；活跃标识数量没有上限，短时间内的连续迁移把路由表和内存撑满。请在模块 gsb/batch58-go-safety-net-06 的文件 connection_id_registry.go 中实现包名 task、核心类型 ConnectionIDRegistry 的连接标识登记模块：按连接签发带路由前缀的标识，维护活跃与退役状态，迁移时先签发新标识再退役最旧的活跃标识。

公开接口：
NewConnectionIDRegistry(cfg CIDConfig) *ConnectionIDRegistry
Config() CIDConfig
OpenConnection(connID, routePrefix string) (ConnectionHandle, error)
CloseConnection(connID string) error
Connection(connID string) (ConnectionHandle, bool)
IssueCID(connID string) (ConnectionID, error)
Migrate(connID string) (ConnectionID, error)
RetireCID(connID, cid string) error
Resolve(cid string) (ConnectionID, error)
ResetToken(connID string) (string, error)
ResetTokenOf(connID string) (string, bool)
ActiveCIDs(connID string) ([]string, error)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() CIDStats

需要落地的行为：
1. 连接编号与路由前缀都不能为空白；路由前缀必须是 8 位小写十六进制字符，否则返回 ErrInvalidPrefix；连接编号为空返回 ErrInvalidConnection。
2. 同一时刻连接编号唯一，重复打开返回 ErrConnectionExists；同一路由前缀只能属于一个打开的连接，冲突返回 ErrPrefixInUse；打开连接数量受配置上限约束，超过返回 ErrConnectionLimit。
3. 打开的连接从代际 1 开始；Connection 返回当前连接摘要与代际，未知连接返回 false。
4. IssueCID 生成的标识由路由前缀、连字符与全局递增的八位十进制序号组成；序号在模块内永不复用。
5. 每个连接的活跃标识数量受配置上限约束，达到上限后签发返回 ErrCIDBudget；失败不得驱逐任何仍活跃的标识。
6. Resolve 对活跃标识返回连接编号与代际；从未签发的标识返回 ErrUnknownCID；已退役的标识返回 ErrCIDRetired。
7. RetireCID 只允许退役本连接的活跃标识；未知标识或属于其他连接的标识返回 ErrUnknownCID；重复退役返回 ErrCIDRetired。
8. Migrate 在同一临界区内先签发新标识再退役最旧的活跃标识；若签发会使活跃数超过上限，返回 ErrCIDBudget 且不退役任何标识。
9. CloseConnection 退役该连接的全部活跃标识并释放路由前缀；关闭后查询活跃标识返回 ErrUnknownConnection，解析其标识返回 ErrCIDRetired；对已关闭连接签发或关闭再次返回 ErrUnknownConnection。
10. 每个连接最多签发一个重置令牌，重复签发返回 ErrResetTokenExists；ResetTokenOf 只返回已经签发的令牌。
11. 关闭的连接编号可以重新打开，新代际必须比上次大一；旧代际的标识保持退役，解析时不得落到新代际，活跃与退役状态必须在解析入口彻底隔离。
12. 快照覆盖打开的连接、每个连接编号的代际、路由前缀、标识的活跃或退役状态、重置令牌与全局签发序号；恢复后上述内容与快照时一致，恢复后新签发的标识不得与快照前的任何标识重复，统计计数用于审计；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：迁移的签发与退役在同一步完成（并发/原子）；标识序号全局单调且退役不可复活（幂等/顺序）；每连接活跃标识数与连接总数各有上限（上限/预算）；快照保留代际与全局序号整体恢复（快照/恢复）。
交付时给出一次迁移前后的活跃标识清单与最旧标识的解析结论，以及关闭再打开同一连接编号后的代际与旧标识结论；解析与代际结论要能由前缀和全局序号复现，不能按样例写死。

## 运行方式

```bash
go test ./...
```
