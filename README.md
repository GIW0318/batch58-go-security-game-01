# batch58-go-safety-net-12

模块路径：`gsb/batch58-go-safety-net-12`
包名：`task`
实现文件：`syn_backlog_guard.go`
用例目录：`tests/`

## 题面

业务端口在半开连接表接近上限时开始拒绝所有新连接；同一源前缀重复发送握手请求仍能继续挤占名额，而已经建立的连接关闭后名额也没有归还。范围是 gsb/batch58-go-safety-net-12 的 syn_backlog_guard.go，包名 task，核心类型 SynBacklogGuard，负责接入防护中的半开表、已建立表、源前缀占用、挑战票据与过期清扫。

公开接口：NewSynBacklogGuard(cfg SynGuardConfig) *SynBacklogGuard；Config() SynGuardConfig；SetNow(now time.Time)；Syn(req SynRequest) (SynDecision, error)；Ack(proof AckProof) (AckResult, error)；Close(sourceAddr string, destPort int) bool；SweepExpired() int；HalfOpenCount() int；EstablishedCount() int；SourceStats(prefix string) SourceStats；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. Syn 要求源地址和源前缀非空、目的端口在 1 到 65535，否则返回 ErrInvalidRequest；同一源地址与目的端口的重复握手返回半开裁决和同一 entry 标识，不新增条目。
2. 半开条目数达到 MaxHalfOpen，或该源前缀的半开加已建立占用达到 PerSourceLimit 时，不能新增半开；此时若未核销挑战票据少于 MaxChallenges 就返回挑战裁决和非空票据，否则返回丢弃裁决并把原因写为 challenge 或 source。
3. 同一连接键在挑战状态下重复握手必须复用同一票据，不增加未核销票据计数；不同连接键各自占用票据预算；挑战票据也受半开存活时限约束，过期后由清扫移除。
4. Ack 对半开条目无需票据即可晋升为已建立；对挑战票据必须提交完全一致的票据才晋升，票据不匹配返回 ErrCookieMismatch 且票据保持未核销，票据核销成功后才占用已建立名额。
5. 已建立连接数达到 MaxEstablished 时再晋升返回 ErrEstablishedLimit，原半开条目或挑战票据保持原状；连接已建立后重复 Ack 返回 ErrAlreadyEstablished。
6. 没有对应半开条目或挑战票据的 Ack 返回 ErrNoHalfOpen；Close 对半开或已建立连接都返回 true 并释放占用，重复关闭返回 false。
7. 源前缀占用按该前缀的半开加已建立条目计数；Close 后对应前缀的已建立占用立即下降；半开条目过期只释放自身，同前缀其他条目与其他前缀不受影响。
8. SweepExpired 使用 SetNow 设置的模块时钟，删除超过 HalfOpenTTL 的半开条目和挑战票据，返回删除总数；未过期的条目必须保留。
9. Snapshot 导出半开表、已建立表、挑战票据及各自时间戳；Restore 整体替换，非法快照返回 ErrBadSnapshot 且保留原状态；恢复后挑战票据仍只能核销一次。
10. 所有准入、核销、关闭与清扫在同一临界区完成；同一连接键的并发握手只能产生一个半开条目，返回的 entry 标识必须一致。
11. HalfOpenCount、EstablishedCount、SourceStats 与 Stats 返回当前视图，不得因读取改变任何计数；审计计数 Stats.Drops 累计丢弃裁决次数。

硬约束：并发与原子（准入、核销、关闭与清扫互斥）；上限与预算（半开表、已建立表、源前缀占用与挑战票据均为硬上限）；幂等与顺序（重复握手复用同一条目与票据）；快照与恢复（三类表与时间戳整体保存）。

验收：交回可构建的模块与测试；全部用例通过；不得修改用例、跳过或按固定输入写死；并发握手与过期清扫自行验证；只做本地实现，仅使用标准库。

## 运行方式

```bash
go test ./...
```
