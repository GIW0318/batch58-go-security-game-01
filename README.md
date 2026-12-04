# batch58-go-game-dev-07

模块路径：`gsb/batch58-go-game-dev-07`
包名：`task`
实现文件：`rollback_frame_replayer.go`
用例目录：`tests/`

## 题面

一局对战在结算时出现两个不同结果：服务端按顺序收到大部分输入，最后又补收到一条两帧前就该到达的指令；补收之后只把指令写进记录，没有重新推进，本地画面与结算摘要对不上。另一局里，两条指令的到达顺序互换，最终摘要却不同，无法判断哪一局才是正确结果。请在一个独立模块 gsb/batch58-go-game-dev-07 的文件 rollback_frame_replayer.go 中，以包名 task、核心类型 RollbackFrameReplayer 实现确定性帧推进与回滚重放：输入按帧号与玩家标识规范排序后累积成摘要，迟到输入在窗口内触发从该帧起重放。

公开接口：NewRollbackFrameReplayer(cfg ReplayConfig) *RollbackFrameReplayer；Config() ReplayConfig；SubmitInput(in Input) (RollbackResult, error)；Advance(frames int) error；Confirm(frame int) error；CurrentFrame() int；ConfirmedFrame() int；InputAt(frame int) ([]Input, error)；Digest() string；BufferedInputs() int；Stats() ReplayStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 帧号从零开始，确认帧初始为负一；玩家名与动作名不能为空，帧号为负返回 ErrInvalidInput。
2. 输入帧不能晚于当前帧，否则返回 ErrFutureFrame；不能小于等于确认帧，否则返回 ErrFrameConfirmed；不能早于当前帧减去回滚窗口，否则返回 ErrOutsideWindow。
3. 同一玩家同一帧内容相同按幂等处理，不改变摘要也不增加已接受计数，返回起始帧负一与重放帧数零；内容不同返回 ErrInputConflict。
4. 玩家总数与单帧输入条数都有上限；新玩家超过总数返回 ErrPlayerBudget，已在该帧的玩家更新不受单帧上限影响，新玩家超过单帧上限返回 ErrFrameFull。
5. 迟到输入触发回滚：从该帧起重放到当前帧，返回起始帧与重放帧数；重放帧数超过历史预算返回 ErrReplayBudget，整次提交不改变状态。
6. 摘要只由种子、当前帧号与按帧号升序、帧内按玩家标识升序排列的输入决定，与提交顺序无关；空帧也要参与摘要。
7. 同一组输入无论先提交后帧还是先提交前帧，最终摘要相同；回滚后的摘要与按顺序提交得到的摘要一致。
8. Advance 只接受非负数，当前帧增加对应数量；推进空帧也改变摘要；负数返回 ErrInvalidAdvance 且当前帧不变。
9. Confirm 只能严格前进且不能超过当前帧；回退或重复确认返回 ErrConfirmBackwards，超过当前帧返回 ErrFutureFrame；确认后该帧及更早帧不再接受输入。
10. InputAt 返回该帧输入按玩家升序的副本，没有输入的帧返回空列表；统计中的已接受、回滚次数与重放帧数随操作累加。
11. 快照保存当前帧、确认帧、输入表、种子与全部计数；恢复是整体替换，恢复后的摘要、可补交范围与统计与快照时一致。
12. 快照损坏返回 ErrBadSnapshot 且现有状态不变；并发提交不同玩家到同一帧都成功，最终摘要与依次提交相同。

硬约束：摘要只由规范序输入与帧号决定，任何提交顺序与重放次数都得到同一摘要；回滚窗口、历史重放预算、玩家总数与单帧输入条数共同限制每次提交，超限按上面口径拒绝且状态不变；快照按当前帧与输入表整体恢复。交付时给出同一条迟到输入在提交前与回滚重放后的摘要，以及一次超出重放预算被拒绝前后的当前帧与摘要。

## 运行方式

```bash
go test ./...
```
