# batch58-go-game-other-02

模块路径：`gsb/batch58-go-game-other-02`
包名：`task`
实现文件：`input_calibration_registry.go`
用例目录：`tests/`

## 题面

换了一个手柄后，同一个摇杆推到底只能走到一半，轻推又直接满偏；另一台设备上存好的校准参数被覆盖，重启后曲线又回到默认。请在模块 `gsb/batch58-go-game-other-02` 的文件 `input_calibration_registry.go` 中实现包名 `task`、核心类型 `InputCalibrationRegistry` 的输入校准注册表，按设备维护校准档位、默认档位与待生效变更。

公开接口：`NewInputCalibrationRegistry(cfg CalibrationConfig) *InputCalibrationRegistry`、`Config() CalibrationConfig`、`PutProfile(profile CalibrationProfile) error`、`SetDefaultProfile(profileID string) error`、`BindDevice(deviceID string, profileID string) (DeviceBinding, error)`、`UnbindDevice(deviceID string) bool`、`StageDeviceProfile(deviceID string, profileID string, tick uint64) (PendingBinding, error)`、`CommitPending(deviceID string, tick uint64) (DeviceBinding, error)`、`DiscardPending(deviceID string) bool`、`Apply(deviceID string, raw InputVector) (InputVector, error)`、`ProfileFor(deviceID string) (CalibrationProfile, bool)`、`Stats() CalibrationStats`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`。

行为与边界：
1. 档位标识非空，死区不小于零，外阈值大于死区且不超过一，曲线指数大于零，模式只能是径向或轴向，否则 `ErrInvalidProfile`。
2. 档位数量达到上限后新增返回 `ErrProfileLimit`；同标识再次写入视为更新，不占新名额，也不改变已有绑定关系。
3. 默认档位必须已存在，否则 `ErrProfileNotFound`；未显式绑定的设备一律使用默认档位。
4. 设备标识非空且档位已存在才能绑定；同一设备重复绑定同一档位幂等返回原绑定，改绑其他档位立即生效并把修订号加一、清掉该设备的待生效项。
5. 未绑定设备使用默认档位；没有默认档位时映射返回 `ErrNoDefaultProfile`，查询也拿不到有效档位。
6. 显式绑定数量达到上限后新设备绑定返回 `ErrDeviceLimit`；重复绑定已有设备不占新名额，解绑后释放名额。
7. 只有已绑定设备才能暂存档位，档位必须已存在；同时只保留一份待生效项，同一设备再次暂存以最新档位替换并递增修订号。
8. 待生效项在提交前不改变映射结果；提交时刻必须严格大于暂存时刻，否则 `ErrTickOrder`；没有待生效项返回 `ErrNoPending`。
9. 丢弃待生效项只移除暂存内容，当前绑定、修订号和映射结果保持不变；没有待生效项时返回 false。
10. 映射先按死区剔除或收缩，再在死区缩放之后应用曲线指数，最后由外阈值把超过阈值的样本归一到满偏；径向按向量长度处理，轴向逐轴处理，反相在曲线之后应用，原始分量先夹到负一到一。
11. `ProfileFor` 返回设备当前生效档位；解绑后回落默认档位，再次解绑也返回 false。
12. 快照保存全部档位、默认档位、设备绑定和待生效项及其修订；恢复后映射结果与提交边界一致；损坏或空快照返回 `ErrBadSnapshot` 且现有状态不变。

硬约束：同一档位与同一原始向量在相同绑定下映射结果确定（确定性/帧序）；绑定、改绑、暂存与提交按修订号推进，重复绑定幂等（幂等/顺序）；档位数量与显式设备数量受上限约束（上限/预算）；快照恢复保留绑定与待生效修订（快照/恢复）。

验收：交付时给出默认档位与设备档位对同一原始向量的输出、提交前后同一向量的输出，以及解绑回落默认后的输出。验收以默认档位、设备档位和解绑回落后的同一向量输出为准。

## 运行方式

```bash
go test ./...
```
