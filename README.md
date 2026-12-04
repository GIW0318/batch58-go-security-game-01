# batch58-go-safety-vuln-03

模块路径：`gsb/batch58-go-safety-vuln-03`
包名：`task`
实现文件：`threat_indicator_window.go`
用例目录：`tests/`

## 题面

威胁指标匹配上线后出现三类偏差：超过有效窗口的域名指标仍在审计告警里命中；同一份主机遥测在一分钟内被同一条指标反复计数，告警量远超实际观测；某条指标撤回后旧修订仍能匹配，新修订的生效时刻又被忽略。另有一次，租户级抑制只对部分主机生效，同一观测在不同主机上结论不一致。需要在本地状态机里把指标修订、生效窗口、命中预算与抑制范围管清楚。

范围是 `gsb/batch58-go-safety-vuln-03` 的 `threat_indicator_window.go`，包名 `task`，核心类型 `ThreatIndicatorWindow`，负责修订替换、窗口判定、抑制过滤与命中计数。公开接口：
NewThreatIndicatorWindow(cfg IndicatorConfig) *ThreatIndicatorWindow
Config() IndicatorConfig
SetNow(now time.Time)
Register(ind Indicator) (IndicatorRecord, error)
Withdraw(indicatorID string, revision int) error
Lookup(indicatorID string) (IndicatorRecord, bool)
Match(obs Observation) ([]IndicatorMatch, error)
Suppress(scope Suppression) error
ActiveCount() int
MatchCount(indicatorID string) int
SweepExpired() int
SuppressionCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() IndicatorStats

需要落地的行为：
1. 注册时编号、类型、值必须非空，类型只接受 domain、ip、sha256，否则返回 ErrInvalidIndicator；置信度必须在 1 到 100 之间；有效截止时刻必须晚于起始时刻。
2. 起始时刻可以晚于当前时刻，指标在起始时刻之前不参与匹配；有效窗口按起始时刻含、截止时刻不含判定。
3. 同一编号只能有一个当前修订；修订号小于或等于当前值返回 ErrRevisionStale；更高修订整体替换旧修订，旧修订立即失效，命中计数从零开始。
4. 当前有效指标数量达到上限时，新增编号返回 ErrIndicatorLimit；更高修订替换当前修订不占新增名额；尚未生效与已过期的指标不占名额。
5. 撤回必须携带当前修订号；小于当前修订返回 ErrRevisionStale；撤回成功后该修订不再匹配，重复撤回返回 ErrAlreadyWithdrawn；撤回不释放编号，重新启用必须使用更高修订。
6. 匹配观测的主机、租户、类型、值与观测时刻必须完整，未知类型返回 ErrInvalidObservation；观测时刻只用于窗口判定，不改变模块当前时刻。
7. 指标的主机列表为空表示不限主机，非空时只匹配列表内主机；租户为空表示不限租户，非空时必须与观测租户完全一致。
8. domain 类型按规范化后精确相等或作为子域后缀匹配；ip 与 sha256 按规范化后精确相等匹配；同一观测对每个指标编号只返回一条结论。
9. 抑制项必须指定主机或租户至少一项，并带到期时刻；抑制在观测时刻仍有效时，该范围内的观测不产生匹配；到期时刻为开区间。
10. 每次观测最多返回配置数量的匹配，按置信度从高到低、同置信度按指标编号升序取；超出部分不返回但计入超额统计。
11. 每个指标修订的命中次数达到上限后不再返回命中；计数只在返回匹配时增加；撤回、过期与替换都不回退计数。
12. 快照覆盖全部指标修订、状态、命中次数、抑制项与绝对到期时刻；恢复后窗口与计数不变；损坏载荷返回 ErrBadSnapshot 且状态不变。

硬约束：注册、替换与撤回必须原子完成；有效指标数量、单次匹配数量与单指标命中次数都有上限；快照按绝对时刻整体恢复，恢复不得让已撤回修订重新参与匹配。交付时给出过期指标与未生效指标的匹配结论、同一观测三条指标的排序与超额数量，以及恢复前后命中计数的对比。

## 运行方式

```bash
go test ./...
```
