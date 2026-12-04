# batch58-go-game-render-01

模块路径：`gsb/batch58-go-game-render-01`
包名：`task`
实现文件：`sprite_clip_sequencer.go`
用例目录：`tests/`

## 题面

精灵动画在两个动作衔接时出现帧序错乱：同一个实体在同一帧里连续收到两次切换请求，最终播放的不是最后请求的动作；一次推进跨越多个帧时，中间被跳过的帧各发了一次事件，业务层收到一串重复事件；往返播放到端点后同一帧被停留了两个帧时长。需要在模块 gsb/batch58-go-game-render-01 的文件 sprite_clip_sequencer.go 中实现包名 task、核心类型 SpriteClipSequencer 的二维精灵剪辑播放器，按显式帧 tick 推进，不读系统时钟。

公开接口：
NewSpriteClipSequencer(cfg SpriteConfig) *SpriteClipSequencer
Config() SpriteConfig
RegisterClip(def SpriteClip) error
ClipCount() int
Play(entityID string, clipName string) (PlaybackState, error)
QueueClip(entityID string, clipName string) (PlaybackState, error)
CancelQueuedClip(entityID string) bool
Advance(entityID string, ticks int) (AdvanceResult, error)
State(entityID string) (PlaybackState, bool)
Stop(entityID string) error
ActiveCount() int
EntityCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 剪辑名称、帧序列、每帧 tick 数与循环模式都必须合法；帧序列不能为空，每帧 tick 数至少为 1，循环模式只能是单次、循环或往返；重复名称返回已存在错误，超过剪辑上限返回上限错误。
2. 播放未注册剪辑返回剪辑不存在；播放新实体会按配置的实体上限检查，超过上限返回实体上限错误。
3. 首次播放从帧序列第 0 项开始，帧内 tick 计数为 0，总 tick 为 0；对已存在实体再次播放同一或另一剪辑会立即从头重启，并清空待切换的剪辑。
4. 单次推进的 tick 数必须在 1 到单次推进上限之间，越界返回预算错误且播放状态不变；对未知实体推进返回实体不存在。
5. 每个 tick 只推进当前帧的帧内计数，达到每帧 tick 数才切换帧；切换后的新帧从帧内计数 0 开始，总 tick 始终按实际消耗累计。
6. 单次剪辑播放到最后帧后进入已结束状态，之后继续推进不再改变帧、不再发事件、也不再累计总 tick；重新播放可以再次启动。
7. 循环播放到末尾后回到第 0 帧并把回环计数加 1；往返播放到两端时反向，端点帧只停留一个帧时长，每完成一次反向把回环计数加 1。
8. 单次推进跨过多个帧时，只为最终停下的当前帧登记至多一个事件，被跨过的中间帧不补发事件；事件名来自剪辑注册时声明的帧事件。
9. 待切换剪辑只登记一个，后续请求替换前一个；当前剪辑与帧位置在等待期间保持不变，切换在帧推进结束的边界生效，生效后新剪辑从第 0 帧开始，切换本身不触发事件帧。
10. 取消待切换返回是否存在待切换；没有待切换时返回 false；停止实体会删除其实体记录并清空待切换，未知实体停止返回实体不存在。
11. 活跃数只统计未结束的实体，实体总数包含已结束实体；同一实体的推进、待切换与停止串行生效，并发推进同一实体后总 tick 必须等于各次推进之和。
12. 快照覆盖剪辑定义、实体播放状态、帧内计数、方向、回环计数、总 tick 与待切换剪辑；恢复后从既有帧位置继续，损坏载荷返回快照错误且保留现有状态。

硬约束：单次推进的帧序与事件登记必须确定（确定性/帧序）；待切换只在帧边界生效（顺序）；单次推进 tick 数与实体、剪辑数量各有上限（上限/预算）；并发推进按总 tick 守恒（并发/原子）；快照恢复保留帧位置与方向（快照/恢复）。交付时给出同一实体两次待切换、跨多帧推进与往返端点三组输入下的剪辑名、帧序号、回环计数和事件清单。

## 运行方式

```bash
go test ./...
```
