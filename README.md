# batch58-go-safety-sys-13

模块路径：`gsb/batch58-go-safety-sys-13`
包名：`task`
实现文件：`pam_chain_evaluator.go`
用例目录：`tests/`

## 题面

本地登录在凭据校验后结果与模块记录对不上：必需的校验模块失败后，后续模块照常执行，最终却被当成登录成功；配置立即终止的模块失败时，后续模块却又跑了一遍；跳转模块被当成叶模块直接取结果，子栈里的实际模块既没进执行清单也没进失败清单。调整登录配置时，同一次登录还会读到一半旧模块、一半新模块，登录结束后的会话模块顺序也无法还原。范围是 gsb/batch58-go-safety-sys-13 的 pam_chain_evaluator.go，包名 task，核心类型 PamChainEvaluator，负责模块栈安装校验、控制标志求值、跳转子栈、代际固定、环境合并、会话逆序关闭与快照恢复。错误统一用 ErrInvalidStack、ErrUnknownPhase、ErrMissingOutcome、ErrSubstackLimit、ErrBadSnapshot。

公开接口：NewPamChainEvaluator(cfg ChainConfig) *PamChainEvaluator；Config() ChainConfig；Install(stacks map[string][]ChainModule) error；Evaluate(phase string, outcomes map[string]ChainOutcome) (ChainResult, error)；CloseSession() []string；ModuleCount(phase string) int；Generation() int；Stats() ChainStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 安装时 ChainModule 的 Name 为空白、Control 不在 ControlRequired、ControlRequisite、ControlSufficient、ControlOptional 之内（依次对应 required、requisite、sufficient、optional）、Jump 指向的阶段不存在、阶段内模块数超过 ChainConfig 的 MaxModulesPerPhase，任一命中整次安装返回 ErrInvalidStack，不能留下半个阶段。
2. 安装成功时整体替换给出的阶段并推进代际，已开始的求值继续使用开始时的代际与模块栈；校验失败时旧代际、旧阶段与会话保持不变，安装计数也不增加。
3. required 模块失败不中断，后续模块继续执行，失败模块按执行顺序记入 ChainResult.FailedModules，整次求值 ChainResult.Outcome 为 OutcomeFailure，ChainResult.StoppedBy 留空。
4. requisite 模块失败立即终止，排在它后面的模块不执行，ChainResult.StoppedBy 记为该模块名，ChainResult.Outcome 为 OutcomeFailure。
5. sufficient 模块成功且此前没有 required 失败时立即终止，ChainResult.StoppedBy 记为该模块名，ChainResult.Outcome 为 OutcomeSuccess；此前已有 required 失败时，sufficient 成功不改变失败结论，也不产生提前终止标记，后续模块继续执行。
6. optional 模块无论成败都不决定整链 ChainResult.Outcome，失败只记入 ChainResult.FailedModules；只由 optional 组成的阶段不因个别失败而判为失败。
7. 带 Jump 的模块只是子栈入口，自身不进入 ChainResult.RanModules，也不贡献 ChainOutcome.Env；其成败取子栈求值结果，子栈实际执行的模块进入 ChainResult.RanModules，失败的按真实名称进入 ChainResult.FailedModules，ChainResult.Jumps 累计本次求值的跳转次数。
8. 子栈递归受 ChainConfig.MaxSubstackDepth 与 ChainConfig.MaxSubstackCalls 约束：跳转成环或嵌套超过 MaxSubstackDepth 返回 ErrSubstackLimit；一次求值内跳转总次数超过 MaxSubstackCalls 同样返回 ErrSubstackLimit，错误返回时不给出一半结果。
9. outcomes 缺少实际会执行的叶模块的 ChainOutcome 返回 ErrMissingOutcome；阶段未安装返回 ErrUnknownPhase；未执行到的模块不要求提供。
10. 只有 ChainOutcome.Success 为真的叶模块贡献 ChainOutcome.Env，按执行顺序合并进 ChainResult.Env，同名键后写覆盖先写；失败模块的环境一律丢弃，不能覆盖先前成功模块的同名键。
11. 并发求值与安装按互斥结算：求值开始时固定代际，整次只读该代际的模块栈，ChainResult.Generation 与所用代际一致；并发安装只影响之后开始的求值，同一次求值不会混用新旧模块，ChainStats 的 Evaluations、Failures 与 ModulesRun 按实际累加。
12. CloseSession 返回最近一次求值执行模块的逆序列表并清空会话，再次调用返回空；快照保存阶段、代际与最近会话，恢复后 ModuleCount、Generation 与 CloseSession 结果一致；畸形或空快照返回 ErrBadSnapshot，恢复失败不改变现有阶段、代际与会话。

硬约束：并发与代际原子、子栈深度与调用预算、快照与恢复、模块执行顺序与关闭逆序的确定性。

验收：交回 pam_chain_evaluator.go，逐条核对四类控制标志的推进与终止、跳转子栈预算、安装代际固定、环境合并与会话逆序关闭；本地构建与行为核对全部通过，不得改交付范围或按固定输入写死。

## 运行方式

```bash
go test ./...
```
