# batch58-go-game-av-02

模块路径：`gsb/batch58-go-game-av-02`
包名：`task`
实现文件：`karaoke_timing_builder.go`
用例目录：`tests/`

## 题面

卡拉 OK 字幕上线后，长句里的逐词高亮总是越走越偏：前半句每个字停留很久，后半句几个字一闪而过；同一条目重新加载一次，旧的高亮区间还能被读到；句首明明留了前奏，第一词却在高亮起点之前就开始变色。请在模块 `gsb/batch58-go-game-av-02` 的文件 `karaoke_timing_builder.go` 中实现包名 `task`、核心类型 `KaraokeTimingBuilder` 的逐词高亮配时器，把每个字幕条目的词序列切成连续、单调的半开高亮区间。

公开接口：`NewKaraokeTimingBuilder(cfg KaraokeConfig) *KaraokeTimingBuilder`、`Config() KaraokeConfig`、`LoadCue(cue KaraokeCue) (CuePlan, error)`、`Plan(cueID string) (CuePlan, bool)`、`WordAt(cueID string, tick int64) (WordTiming, bool)`、`HighlightIndex(cueID string, tick int64) (int, bool)`、`Revision(cueID string) (uint64, bool)`、`DropCue(cueID string) bool`、`CueCount() int`、`Stats() KaraokeStats`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`。

行为与边界：
1. 条目标识非空，起始刻度不小于零，结束刻度大于起始刻度，前奏不小于零且不超过配置上限，起始加前奏必须早于结束；词数落在一到上限之间，每个词文本非空、权重至少为一，否则返回 `ErrInvalidCue`，且不改变已有计划。
2. 高亮总时长等于结束刻度减起始刻度再减前奏；总时长必须至少容纳每个词的最小刻度，否则返回 `ErrDurationTooShort`。
3. 前奏只顺延高亮起点，高亮终点仍是条目结束刻度；最后一个词的区间要完整覆盖到条目结束，不能因为前奏而缩短。
4. 每个词先拿最小刻度作为基线，剩余时长按权重比例用整除分配；整除后剩下的刻度从索引最小的词开始逐个补一，直到分完。
5. 所有区间首尾相接：第一个词从高亮起点开始，后一个词的起点等于前一个词的终点，最后一个词的终点等于高亮终点。
6. 查询返回计划的副本；修改副本里的词序、文本或区间不得影响已加载的计划。
7. `WordAt` 按半开区间判定：刻度早于高亮起点、等于或晚于高亮终点、或条目不存在时返回 false；同一刻度只命中一个词。
8. `HighlightIndex` 与 `WordAt` 使用同一套边界；新条目的修订号从 1 起算，未知条目查询修订号返回 false。
9. 同一条目标识再次加载会以新计划原子替换旧计划并把修订号加一；已存在标识的重载不占新条目名额，替换前的计划不得再被读到。
10. 条目数量达到上限时，只有新标识会被拒绝并返回 `ErrCueLimit`；`DropCue` 移除计划并返回是否存在，移除后释放名额。
11. 统计给出当前条目数、累计加载次数、累计移除次数和已知条目的高亮查询次数；未知条目的查询不计数。
12. 快照保存全部计划、修订号与计数；恢复后高亮区间、修订号与查询边界保持一致，损坏或空快照返回 `ErrBadSnapshot` 且现有计划不变。

硬约束：同一时间线按整数刻度确定性切分，每个词只命中一个半开区间（确定性/帧序）；最小词长、词数与条目数受上限约束（上限/预算）；同一条目重载必须整份替换，读方不能看到半旧半新的计划（并发/原子）；快照按修订整体恢复（快照/恢复）。

验收：交付时给出同一句三个词按权重分出的区间与剩余刻度落到哪个词，再给出带前奏的句首第一词区间，以及同一条目重载前后的修订号。验收以同一句的分词区间、前奏句首区间与重载修订号为准。

## 运行方式

```bash
go test ./...
```
