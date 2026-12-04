# batch58-go-game-av-06

模块路径：`gsb/batch58-go-game-av-06`
包名：`task`
实现文件：`audio_jitter_buffer.go`
用例目录：`tests/`

## 题面

语音房间在弱网下出现金属回声：乱序到达的包按到达顺序播放；已经补过静音的序号又收到迟到包，同一段语音播两遍；连续缺包时接收端一直补静音，播放时间轴越拖越远。现有实现用切片下标当序号，既不处理 16 位回绕，也不区分预缓冲与播放中。需要把包序号、播放头、补静音与待播上限收敛为确定性播放。范围是 gsb/batch58-go-game-av-06 的 audio_jitter_buffer.go，包名 task，核心类型 AudioJitterBuffer，负责收包、排序、预缓冲、补静音与状态快照。

公开接口：
NewAudioJitterBuffer(cfg JitterConfig) (*AudioJitterBuffer, error)
Config() JitterConfig
Push(packet AudioPacket) (PushResult, error)
Pop() (PlayoutChunk, bool)
Pending() int
Started() bool
NextSeq() (uint16, bool)
SetTargetDepth(depth int) error
Reset()
Stats() JitterStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 配置要求预缓冲深度大于零、待播包上限大于零、深度不超过上限、补静音上限大于零、单包帧数上限大于零，否则返回 ErrInvalidConfig。
2. Push 校验包帧数在 1 到单包上限之间；非法包返回 ErrInvalidPacket 且不改变任何计数或缓冲内容。
3. 序号是 16 位无符号数，跨过 65535 回到 0 时按扩展序号继续排列，回绕后的新包不能因为数值变小而被当成迟到包。
4. 第一个包建立播放头；播放尚未开始时，比当前播放头更早的包可以把播放头前移，以便预缓冲接受乱序到达；一旦开始播放，任何早于下一序号的包返回 ErrLatePacket 并累计迟到数。
5. 同一序号的待播包重复提交返回 ErrDuplicateSeq 并累计重复数；待播包达到上限时新包返回 ErrBufferFull，不得驱逐已有包。
6. 预缓冲达到目标深度后开始播放；开始前 Pop 返回 false；开始后 Pop 按序号顺序返回包，缺失的序号按补静音规则处理。
7. 下一序号缺失但存在更晚的待播包时，Pop 返回该缺失序号的补静音块并累计补静音数；若没有任何更晚的包，Pop 返回 false 且不推进播放头。
8. Push 结果报告是否接受、扩展序号、当前待播数与是否已开始；Stats 报告接收、播放、补静音、重复、迟到、跳过、待播、开始状态与下一序号。
9. SetTargetDepth 只接受 1 到待播上限之间的值，越界返回 ErrTargetDepth；播放开始后下调目标深度不会丢弃已缓冲包，只在 Reset 之后的下一次预缓冲生效。
10. 连续补静音达到上限后，若仍有更晚的待播包，播放头直接跳到最早的待播序号，累计跳过数并继续播放，不得无限补静音。
11. Reset 清空待播包、播放头、开始状态与全部计数，下一次 Push 重新建立预缓冲。
12. 快照包含配置、开始状态、播放头、全部待播包与计数；恢复后待播数、下一序号与 Stats 一致；损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：播放必须严格按扩展序号推进（确定性/帧序）；待播上限与补静音上限同时生效（上限/预算）；同一序号的并发提交只能有一个成功（并发/原子）；快照恢复不得改变播放头或复活已播放序号（快照/恢复）。

交付时给出一次乱序到达后的播放序列，以及补静音前后同一序号的迟到结论；随包测试全部通过，不得修改测试、跳过或按固定输入写死；只做本地实现，仅依赖标准库。

## 运行方式

```bash
go test ./...
```
