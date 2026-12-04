# batch58-go-safety-vuln-10

模块路径：`gsb/batch58-go-safety-vuln-10`
包名：`task`
实现文件：`image_layer_provenance.go`
用例目录：`tests/`

## 题面

镜像扫描结果与最终运行环境对不上：同一个压缩库在上层镜像里已经被删除，扫描报告仍把它列为高危漏洞；另一台主机上同名库被后一层镜像替换成新版本，报告却仍按旧版本判定，运维按报告回滚了本来正常的构建，真正有问题的层反而被漏掉。根因是镜像层叠加没有按顺序重放：目录遮罩、同名覆盖与删除标记被当成互不相关的条目，最终可见集合、包的写入层和漏洞命中各算各的。范围是 gsb/batch58-go-safety-vuln-10 的 image_layer_provenance.go，包名 task，核心类型 LayerProvenance，负责按提交顺序维护层清单、解析最终可见包索引、记录每个包的最后写入层，并只对最终可见版本给出漏洞审计结论。

公开接口：NewLayerProvenance(cfg ProvenanceConfig) *LayerProvenance；Config() ProvenanceConfig；AddLayer(m LayerManifest) (LayerReport, error)；Resolve(name string) (ResolvedPackage, bool)；Attribute(name string) (Attribution, bool)；VisiblePackages() []ResolvedPackage；Audit(name string, badVersions []string) (AuditFinding, bool)；Tombstones() []string；LayerCount() int；PackageCount() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. LayerID 或 Digest 为空、条目动作为空或未知、add 条目缺少版本或路径时返回 ErrInvalidLayer，且不改动任何状态，调用方可以继续使用旧索引。
2. 同一 LayerID 再次提交返回 ErrLayerExists；不同 LayerID 但 Digest 已登记返回 ErrDigestReuse，两种冲突都按先来后到拒绝，不覆盖原层。
3. 层数达到 MaxLayers 返回 ErrLayerBudget；单层条目数超过 MaxEntriesPerLayer 或累计包名数超过 MaxTrackedPackages 返回 ErrEntryBudget；预算按整层预检，任何一条超限都不产生部分写入。
4. add 条目写入可见索引，后续层同名 add 覆盖版本、路径与归属层，可见索引中只保留一条，旧版本不再被审计命中。
5. remove 条目移除同名包，并在 Tombstones 中留下名字；已移除的包不再参与 Audit，墓碑只保留名字，不保留旧版本内容。
6. opaque 条目按路径前缀隐藏所有下层可见包，本层新增的条目不受影响；前缀按字符串前缀逐字比较，不做路径规范化。
7. 被移除或被遮罩的包重新 add 后恢复可见，Tombstones 中的名字同步清除，归属指向新的写入层。
8. Attribute 对可见包返回 visible 与写入层，对已移除包返回 removed 与执行移除的层；未知名字返回 false，不伪造归属。
9. VisiblePackages 按包名升序返回，顺序不随提交次序变化，每次查询重新排序而不依赖 map 遍历；Audit 只匹配最终可见版本。
10. 快照必须含层清单、摘要登记与最终索引；恢复后的层数、可见集合与墓碑与原索引等价，重复摘要仍被拒绝，后续追加层继续生效。
11. 任意时刻并发 AddLayer 同一 LayerID 只能有一个成功，其余返回 ErrLayerExists，索引不出现半层；不同 LayerID 并发提交各自成功且计数准确。
12. 快照字节损坏或为 nil 时返回 ErrBadSnapshot，原有索引保持可用，层数、包数与墓碑都不改变。

硬约束：AddLayer 的校验、预算检查与写入必须原子完成，并发提交不得出现半层或摘要重复登记；快照与恢复要保留层顺序、摘要登记与墓碑；层数、单层条目数和累计包名数都有硬上限，超限只能整层拒绝。

验收：交回可见包索引、被移除包的归属层与恢复后的摘要拒绝结果；本地自测全部通过；不得改测试或按固定输入写死，只做本地实现。

## 运行方式

```bash
go test ./...
```
