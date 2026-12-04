# batch58-go-game-av-03

模块路径：`gsb/batch58-go-game-av-03`
包名：`task`
实现文件：`rendition_ladder_arbiter.go`
用例目录：`tests/`

## 题面

同一部影片连播几段之后，播放器在清晰度之间来回跳：吞吐量只下降一点，画面就从最高清晰度跌到最低；缓冲还很充足，清晰度却迟迟不回升；码率估算短时抖动时，刚选中的高清晰度下一段又被换掉，切换记录里连续几个分段出现多次切换。追查发现选择只看当段估算，既没有缓冲门槛和迟滞余量，也没有切换次数约束，同一分段重复裁决还会再次记账。请在模块 `gsb/batch58-go-game-av-03` 的文件 `rendition_ladder_arbiter.go` 中实现包名 `task`、核心类型 `RenditionLadderArbiter` 的清晰度阶梯裁决器：只在分段边界选择一档清晰度，并把每次切换计入历史。

公开方法签名：
NewRenditionLadderArbiter(cfg AbrConfig) *RenditionLadderArbiter
Config() AbrConfig
Decide(segment int64, estimateKbps int, bufferSegments int) (SwitchDecision, error)
Current() AbrState
Pin(index int) error
Unpin() error
PinnedIndex() (int, bool)
Reset(startIndex int) error
SwitchHistory() []SwitchRecord
RenditionCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 清晰度集合至少两档，名称非空且互不相同，码率按严格递增排列；安全系数取一到一百，向上余量、向下余量与缓冲下限都不得为负，紧急缓冲不得大于缓冲下限，窗口长度至少为一，起始档必须落在集合内；任一条不满足时，Decide 返回 ErrInvalidConfig。
2. 分段号不得为负，估算码率必须大于零，缓冲分段数不得为负，否则返回 ErrInvalidRequest；分段号必须严格递增，回退返回 ErrSegmentOrder；同一分段重复调用直接返回该分段的首次结论，不再新增切换记录。
3. 本段可用码率等于估算码率乘安全系数再除以一百并向下取整；目标档取码率不超过可用码率的最高一档，没有可用档时取最低档。
4. 向上切换每段最多一档，并要求缓冲分段数不低于缓冲下限、候选档码率加上向上余量不超过可用码率，否则保持当前档。
5. 向下切换直接落到目标档，但当前档码率减去可用码率不超过向下余量时保持不动，避免轻微抖动触发切换。
6. 缓冲分段数不超过紧急缓冲时忽略余量与目标档，直接落到最低档并记原因为 panic；已在最低档则不产生切换记录，原因仍为 steady。
7. Pin 把目标档压到给定索引，索引越界返回 ErrPinRange；钉住的索引低于当前索引时下一次裁决直接向下切换，等于当前索引时保持不动；没有钉住时 Unpin 返回 ErrNotPinned。
8. 切换额度按包含当前分段的最近指定个数的分段统计已发生的切换数，达到上限后的切换被抑制，原因记为 budget，当前档不变；额度为零表示不限制。
9. 决策原因只能取 steady、up、down、panic、budget 之一；切换历史按分段号递增记录起止档与原因；Current 返回当前分段、当前档、切换总数与窗口内切换数。
10. Reset 清空当前索引、分段号、最近决策、历史、钉住与窗口计数，起始索引越界返回 ErrPinRange。
11. 快照覆盖当前档、最近分段、最近决策、切换历史与钉住；恢复后同一分段重复调用仍返回恢复的最近决策；损坏载荷返回 ErrBadSnapshot 且现有状态不变。
12. 并发裁决同一分段只能产生一条切换记录，所有调用看到同一结论；同一分段内估算码率变化不重新裁决，直接复用首次结论；Reset 同时清除钉住与窗口计数；紧急缓冲优先于钉住。

硬约束：分段号严格递增且同一分段裁决幂等（确定性/帧序）；切换额度按分段窗口封顶（上限/预算）；并发裁决只落一条记录（并发/原子）。交付时给出连续若干分段的起止档、原因与窗口内切换数，并让被额度抑制的那一段与真正切换的那一段能逐行对上。

## 运行方式

```bash
go test ./...
```
