# batch58-go-game-other-01

模块路径：`gsb/batch58-go-game-other-01`
包名：`task`
实现文件：`save_conflict_arbiter.go`
用例目录：`tests/`

## 题面

云存档同步在两个设备上出现互相覆盖：玩家在台式机与掌机各推进了一段，后上传的一方把前一方直接覆盖，前一段进度无法找回；同一设备的客户端在确认丢失后又提交了一次相同版本，服务端为它分配了新代际；冲突提示关闭后再次上传，服务端没有要求先处理未决冲突，直接接受了新版本。需要在模块 gsb/batch58-go-game-other-01 的文件 save_conflict_arbiter.go 中实现包名 task、核心类型 SaveConflictArbiter 的存档槽冲突裁决，用设备版本向量判断先后，遇到并发版本只登记待裁决冲突，不自动挑选赢家。

公开接口：
NewSaveConflictArbiter(cfg SaveConfig) (*SaveConflictArbiter, error)
Config() SaveConfig
Upload(version SaveVersion) (UploadResult, error)
Current(slotID string) (SaveVersion, bool)
Pending(slotID string) (PendingConflict, bool)
Resolve(slotID string, conflictID string, chooseChallenger bool) (ResolveResult, error)
Abort(slotID string, conflictID string) (SaveVersion, error)
History(slotID string) ([]SaveVersion, error)
SlotCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 槽位上限与每槽版本保留数必须为正；构造时校验，非法配置返回配置错误。
2. 上传要求槽位、设备与内容摘要非空，版本向量至少一项，键非空且计数为正；摘要相同但版本向量相同视为重复提交。
3. 新槽位首次上传直接成为第 1 代当前版本；槽位数量达到上限时创建新槽返回槽位上限错误。
4. 已有当前版本且无待裁决冲突时，上传向量严格覆盖当前向量（各项不小于且至少一项更大）则接受为新一代；当前向量严格覆盖上传向量则返回陈旧版本。
5. 两边向量相等且摘要相同返回重复版本，不分配新代际；两边向量相等但摘要不同视为并发分叉，登记待裁决冲突。
6. 两边向量互不覆盖时视为并发，登记待裁决冲突；当前版本与已登记冲突都保持不变，冲突结果包含冲突标识、基准版本与挑战版本。
7. 存在待裁决冲突时，新的上传一律返回冲突未决，不得自动合并、覆盖或替换挑战版本。
8. 裁决只能由 Resolve 显式选择基准或挑战一方；所选内容成为新当前版本，代际在原当前代际上加一，冲突随即关闭。
9. 裁决后的版本向量取双方向量的逐项最大值，而不是所选一方的原向量；另一方作为归档版本保留在历史中。
10. 放弃冲突只关闭冲突并归档挑战版本，当前版本保持原代际与内容；冲突标识不符或没有待裁决冲突返回冲突不存在。
11. 历史按代际升序返回该槽见过的版本，包含当前版本与归档版本；每槽保留数达到上限时只淘汰最旧的归档版本，当前版本永不淘汰。
12. 同一槽位的上传与裁决串行生效；并发上传同一覆盖版本只能有一个被接受；快照覆盖槽位、当前版本、历史、待裁决冲突与冲突计数，损坏载荷返回快照错误且保留现有状态。

硬约束：同一槽位的向量比较、代际分配与冲突登记在同一临界区完成（并发/原子）；重复上传按摘要与向量幂等拒绝（幂等/顺序）；槽位数量与每槽保留版本数有上限（上限/预算）；快照恢复保留当前版本与待裁决冲突（快照/恢复）。交付时给出并发分叉、双方裁决与放弃冲突三组输入下的代际、摘要、历史条数与冲突标识。

## 运行方式

```bash
go test ./...
```
