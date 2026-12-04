# batch58-go-game-av-05

模块路径：`gsb/batch58-go-game-av-05`
包名：`task`
实现文件：`channel_bed_remapper.go`
用例目录：`tests/`

## 题面

过场动画的环绕声切到立体声输出后，对白所在的声道整段消失，超低音被重复计入左右两路，输出峰值越过设备允许的上限；同一个镜头在段落交界的那一帧还出现定位跳变，因为前后两帧用了不同的下混表。请在模块 `gsb/batch58-go-game-av-05` 的文件 `channel_bed_remapper.go` 中实现包名 `task`、核心类型 `ChannelBedRemapper` 的声道声床下混模块：登记声道布局与下混规则，按帧号维护目标声床，把各声源声道的电平按权重合并到目标声道，并在合计越过峰值预算时整帧拒绝。

公开接口：
NewChannelBedRemapper(cfg RemapConfig) *ChannelBedRemapper
Config() RemapConfig
RegisterLayout(name string, channels []string) error
Layout(name string) ([]string, bool)
RegisterDownmix(rule DownmixRule) error
Downmix(id string) (DownmixRule, bool)
SetTargetLayout(name string, atFrame uint64) error
TargetAt(frame uint64) (string, error)
AddSource(spec SourceSpec) error
RemoveSource(id string, atFrame uint64) error
ActiveSources(frame uint64) ([]string, error)
PlanFrame(frame uint64) (FramePlan, error)
PeakFor(frame uint64, channel string) (int64, error)
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() RemapStats

需要落地的行为：
1. 布局名与声道名都不能为空白，同一布局内声道不得重复，布局名全局唯一，重复登记返回 ErrLayoutExists；Layout 返回副本，外部改写不得影响已登记内容。
2. 下混规则编号唯一；起止布局必须已登记；每个单元只能引用对应布局中存在的声道；权重取 0 到 1000 的整数；同一来源声道的权重合计不得超过 1000；同一来源与目标声道只能出现一次。
3. 来源布局包含超低音声道时，该声道的规则终点只能是目标的超低音声道；目标没有超低音声道时不得登记对应单元，整路在计划中直接丢弃，不能并入其他声道。
4. 目标声床按帧号排期，帧号从 1 开始且必须严格递增；同一帧重复排期或向更早的帧排期返回 ErrFrameOrder；某一帧尚未有生效的目标声床时返回 ErrNoTarget；TargetAt 必须能重建任意已排期帧当时的目标。
5. 声源编号唯一，登记时布局与规则必须存在且规则的起点等于声源布局；电平表的键必须是该布局的声道，电平不得为负；起始帧不得为零。
6. 声源从起始帧（含）生效，到移除帧（不含）失效；移除帧必须晚于起始帧，重复移除或移除未知声源返回 ErrUnknownSource；声源总数受配置上限约束，达到上限后新增返回 ErrSourceLimit，移除后的编号不得再次登记。
7. PlanFrame 只把规则终点等于该帧目标声床的声源纳入计划，其余声源不参与本帧；计划中的声源按编号升序给出，目标声道的每个键即使没有贡献也要以零出现。
8. 每个来源声道的贡献按“电平乘权重再除以 1000 向下取整”计算，同一目标声道的贡献相加。
9. 任一目标声道的合计超过峰值预算时，PlanFrame 与 PeakFor 都返回 ErrPeakExceeded，不返回部分计划；合计恰好等于预算视为通过。
10. 目标声床切换后，规则终点不匹配新目标的声源立即退出计划；切换不得改写切换帧之前已经给出的帧结论，历史帧仍按当时的排期与声源生效区间重放。
11. 布局、规则、声源、移除帧与目标时间线一起进入快照；恢复后任意帧的计划结果不变，损坏载荷返回 ErrBadSnapshot 且现有内容不变；恢复是整体替换。
12. 并发登记、排期与计划读取必须互斥，成功写入必须在后续读取中完整可见，不得出现半个声源或半个目标。

硬约束：目标声床与声源生效帧按帧序裁决（确定性/帧序）；峰值预算与声源上限同时生效（上限/预算）；快照恢复必须保留按帧的历史排期（快照/恢复）；并发写入与读取互斥（并发/原子）。
交付时给出多声源合并前后的逐声道合计，以及切换前后各一帧纳入计划的声源清单；结论要能由登记与帧号复现，不能按样例写死。

## 运行方式

```bash
go test ./...
```
