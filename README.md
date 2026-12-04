# batch58-go-game-av-04

模块路径：`gsb/batch58-go-game-av-04`
包名：`task`
实现文件：`track_interleave_muxer.go`
用例目录：`tests/`

## 题面

录制回放里，同一时刻的音频包偶尔排在视频包前面，起播出现一帧黑屏；分段点落在音频包上，播放器要等到下一个关键帧才能解码；收尾被重复调用时，同一批包写了两遍，文件尾部多出一段重复内容；水位推进后仍有旧包到达，已经写出的时间段被回填。范围是 gsb/batch58-go-game-av-04 的 track_interleave_muxer.go，包名 task，核心类型 TrackInterleaveMuxer，负责多轨录制包的待写缓冲、按水位释放与关键帧分段。

公开接口：
NewTrackInterleaveMuxer(cfg MuxConfig) *TrackInterleaveMuxer
Config() MuxConfig
RegisterTrack(trackID string, priority int, video bool) error
Submit(p Packet) (SubmitResult, error)
Finalize() ([]MuxedPacket, error)
CurrentSegment() SegmentInfo
Segment(index int) (SegmentInfo, bool)
PendingCount(trackID string) int
ReleasedCount() int
Watermark() int64
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 轨道标识非空、优先级非负，否则返回 ErrInvalidTrack；重复注册返回 ErrTrackExists；收尾后注册与提交都返回 ErrFinalized。
2. 时间戳与负载大小不得为负，否则返回 ErrInvalidPacket；未注册轨道返回 ErrUnknownTrack。
3. 包的迟到判断以已见最大时间戳减去允许迟到量为界，低于该界或落在已释放水位及之前返回 ErrPacketTooLate。
4. 每条轨道的待写缓冲受配置上限约束，达到上限返回 ErrTrackBufferFull，包不进入缓冲，也不改变水位；被拒绝的包不占用到达序。
5. 释放条件严格小于已见最大时间戳减去允许迟到量；同一时间戳按轨道优先级、再按到达序排列。
6. 已见最大时间戳的包在没有后续包时保持待写，只有收尾才写出。
7. 分段只在视频轨道的 keyframe 上切开，并且当前段起点到该关键帧的累计时长达到目标；音频包永不触发分段，音频包上的 keyframe 标记也不切段。
8. 首个释放包开启分段；分段序号从零递增，封段后不可再写入；分段统计包含起止时间、包数与字节数，字节数按负载大小累加，空负载也占一个包。
9. 收尾按同一排序规则释放全部待写包并封闭最后一段；重复收尾返回空结果，不改变已释放计数与分段统计。
10. 水位等于最后一个释放包的时间戳；没有释放过时为负一；已释放计数只增不减。
11. 快照保存轨道、待写包、已释放包、分段、水位、到达序与收尾状态；恢复后到达序沿用原计数，后续同刻包排在已释放包之后。
12. 恢复损坏载荷返回 ErrBadSnapshot 且现有缓冲与分段不变；所有判断只依赖提交的时间戳与模块内计数，不读系统时钟；恢复失败时不得部分替换轨道、缓冲或分段。

硬约束：释放与收尾的顺序固定且收尾幂等（顺序/幂等）；每轨待写与分段时长受上限约束（上限/预算）；同一时间戳的排列由优先级与到达序唯一确定（确定性/帧序）；快照恢复保留待写与水位（快照/恢复）。

交付时给出同一时刻视频与音频的释放顺序、分段切换点的时间戳，以及重复收尾前后的已释放计数与分段统计。验收以音视频释放顺序、分段切换时间戳与重复收尾计数为准。

## 运行方式

```bash
go test ./...
```
