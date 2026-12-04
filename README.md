# batch58-go-game-dev-12

模块路径：`gsb/batch58-go-game-dev-12`
包名：`task`
实现文件：`build_strut_ledger.go`
用例目录：`tests/`

## 题面

基地建造的支撑距离在被拆除后没有重新传播，玩家拆掉一段支撑后仍能看到悬空的墙体和地板，放置时也出现过先落地基、后落墙板却只成功一半的情况。拆除后重新进入基地仍能看到旧模型，服务端记录与玩家可见结果长期不一致。范围是 gsb/batch58-go-game-dev-12 的 build_strut_ledger.go，包名 task，核心类型 BuildStrutLedger，负责建造件登记、支撑距离计算、拆除连带、tick 放置名额与状态快照。错误统一用哨兵错误表达：ErrInvalidPiece、ErrDuplicatePiece、ErrDuplicateCell、ErrUnsupported、ErrPieceNotFound、ErrPlaceBudget、ErrTickNotAdvanced、ErrBadSnapshot。

公开接口：NewBuildStrutLedger(cfg StrutConfig) *BuildStrutLedger；Config() StrutConfig；SetTick(tick int64) error；Place(piece StrutPiece) (StrutRecord, error)；BatchPlace(pieces []StrutPiece) ([]StrutRecord, error)；Remove(id string) ([]string, error)；PreviewRemove(id string) ([]string, error)；Lookup(id string) (StrutRecord, bool)；SupportDistance(id string) int；Stats() StrutStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 建造件类型只能是 foundation、wall、floor、ramp 四种；编号为空、类型未知、坐标为负、层号超过上限或地基不在第零层，一律按无效件拒绝，且不改变任何状态。
2. 同一编号只能出现一次，同一格同一层只能放一件；重复编号与占用格分别返回对应错误，不能先覆盖再报错。
3. 地基的支撑距离固定为零；非地基的支撑距离取同层四邻与正下方相邻件中最小距离加一，没有任何相邻支撑件时不可放置。
4. 支撑距离超过上限的建造件不能落地；已有件因拆除失去支撑时必须一并移除，移除唯一地基时上方整条失撑链必须整体消失，不能只删请求件而留下悬空记录。
5. 批量放置按提交顺序在副本上逐件试算，前件可以作为后件的支撑；任意一件失败则整批零变更，不能出现只落地一部分的情况。
6. 每逻辑 tick 的放置数量有上限，单件与整批都消耗名额；tick 只能严格前进，相同或更小的 tick 拒绝，前进后名额清零。
7. 拆除返回实际移除的全部编号，请求件排在最前，其余按层号从大到小、同层按编号升序排列，顺序必须稳定。
8. 拆除预演返回与真实拆除相同的编号序列，但不改变建造件、支撑距离或任何计数，可以连续调用。
9. 并发放置与拆除按互斥方式结算：同一格并发放置只允许一件成功，同一件并发拆除只允许一次生效，级联不能重复执行。
10. 快照保存全部建造件、当前 tick 与本 tick 已用名额；恢复后支撑距离与连带拆除结果必须与原来一致，剩余名额继续有效，畸形快照拒绝且不改变现状态。
11. 编号索引、格占用索引与支撑关系必须同步更新，任何失败路径都不得留下半件、重复占用格或以已移除件为支撑的记录。

硬约束：并发与原子性、快照与恢复、每 tick 名额上限、拆除顺序确定性。

验收：交回 build_strut_ledger.go 与配套行为测试，重点核对批量放置的零残留、级联移除的完整编号序列和快照恢复后的名额延续；本地完整测试运行必须全部通过，不得改测试、跳过或按固定输入写死。

## 运行方式

```bash
go test ./...
```
