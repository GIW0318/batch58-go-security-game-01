# batch58-go-game-av-08

模块路径：`gsb/batch58-go-game-av-08`
包名：`task`
实现文件：`voice_slot_allocator.go`
用例目录：`tests/`

## 题面

混音服务在满声部场景下连续错乱：新声部把释放尾中的旧声部当成可抢占对象，淡出被截断，输出出现爆音；固定优先级下两名调用方同时请求同一声部标识，两条路径都报告启动成功，统计里出现两份同标识声部；一次快照恢复后，原本排在后面的低优先级声部先被提升，待播顺序整段错位。需要在模块 gsb/batch58-go-game-av-08 的文件 voice_slot_allocator.go 中实现包名 task、核心类型 VoiceSlotAllocator 的混音声部分配器，用固定槽位、每分组上限与释放尾管理播放、释放和待播三种状态。

公开接口：
NewVoiceSlotAllocator(cfg VoiceConfig) (*VoiceSlotAllocator, error)
Config() VoiceConfig
Frame() int64
StartVoice(req VoiceRequest) (Voice, error)
StopVoice(voiceID string) (Voice, error)
ResumeVoice(voiceID string) (Voice, error)
Advance(frames int) (AdvanceResult, error)
VoiceInfo(voiceID string) (Voice, bool)
Voices() []Voice
VirtualVoices() []Voice
SlotCount() int
Stats() VoiceStats
Snapshot() ([]byte, error)
Restore(data []byte) error

故障与边界：
1. 槽位总数、每分组上限、释放帧数与待播上限必须有效；前三者为正，待播上限非负；非法配置返回 ErrInvalidConfig。
2. 声部标识与分组标识都非空，空值返回 ErrInvalidRequest；同一标识在播放、释放或待播任一状态时再次启动返回 ErrVoiceExists。
3. 有空闲槽位且分组未达上限时，新声部占用最小空闲槽位，状态为播放，起始帧等于当前逻辑帧，并分配递增的到达序号。
4. 分组达到上限时，只能在同一分组内抢占优先级严格更低的播放声部；没有则进入待播或拒绝，不得占用其他分组槽位突破上限。
5. 分组未超限但槽位已满时，在全部播放声部中选优先级最低者；同优先级按起始帧更早、再按标识字典序更小；只有新优先级严格更高才抢占，否则待播或拒绝。
6. 释放尾中的声部仍占槽位并计入分组上限，但不作为抢占对象；抢占只移除播放声部，被抢占者立即退出且不进入释放尾。
7. StopVoice 把播放声部转为释放，剩余帧数等于配置值；释放中声部返回 ErrVoiceNotPlaying；待播声部直接取消并释放名额；未知标识返回 ErrVoiceNotFound。
8. ResumeVoice 只对释放中的声部生效：释放尾未走完前调用，声部回到播放并保留已播放帧数；播放、待播或未知标识返回 ErrVoiceNotPlaying 或 ErrVoiceNotFound；释放尾走完的声部不可恢复。
9. Advance 按帧数推进逻辑帧与声部进度；释放剩余帧数降到零或以下的声部被移除并释放槽位，返回值列出其标识；负帧数返回 ErrInvalidRequest，零帧数不改变状态。
10. 槽位释放后按待播序列提升：优先级高者先，其次到达序号早者，再其次标识字典序小者；若最靠前的待播声部所属分组已达上限，跳过它继续看后一个，被跳过者保留原位，不得丢失或重排。
11. 待播序列满后无法入槽的新声部返回 ErrVoiceQueueFull；Voices 按槽位升序返回播放与释放声部，VirtualVoices 按提升顺序返回待播声部；VoiceInfo 返回副本，外部改写不影响内部。
12. 快照覆盖配置、逻辑帧、到达序号、槽位与声部状态、释放剩余帧数、待播顺序与累计计数；恢复后释放倒计时与待播提升顺序一致，损坏快照返回 ErrBadSnapshot 且状态不变。

硬约束：槽位占用、抢占与待播提升在同一互斥区内完成，同标识并发启动只有一个成功（并发/原子）；释放尾可回滚为播放，抢占立即退出，操作不得留下半占用槽位（恢复/回滚）；释放倒计时、槽位顺序与待播提升顺序固定（确定性/帧序）；槽位、分组与待播数量都有硬上限（上限/预算）；快照恢复保留释放倒计时与待播序列（快照/恢复）。

请交回满槽位抢占依据、同标识并发启动的成败，以及恢复后释放倒计时与待播提升顺序。

## 运行方式

```bash
go test ./...
```
