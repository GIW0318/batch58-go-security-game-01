# batch58-go-safety-net-13

模块路径：`gsb/batch58-go-safety-net-13`
包名：`task`
实现文件：`dns_cookie_gate.go`
用例目录：`tests/`

## 题面

递归解析器在没有来源校验的情况下接受过伪造应答，表现为同一地址在调用方 Cookie 变化后仍被当成合法、密钥换代后旧 Cookie 长期可用，以及坏 Cookie 没有触发隔离。解析服务在同一来源短时间内反复收到伪造应答时也缺少可核对的计数，运维只能靠抓包判断。范围是 gsb/batch58-go-safety-net-13 的 dns_cookie_gate.go，包名 task，核心类型 DnsCookieGate，负责服务端 Cookie 签发、来源认证、地址与调用方 Cookie 绑定、密钥纪元轮换、坏 Cookie 计数与来源隔离。错误统一用 ErrInvalidRequest 与 ErrBadSnapshot，验证结论用 valid、refresh、expired、invalid、quarantined 五种状态。旧 Cookie 的宽限处理直接影响递归侧的缓存命中与伪造应答拦截率，服务端 Cookie 必须能在不依赖外部服务的前提下核对。

公开接口：NewDnsCookieGate(cfg CookieConfig) *DnsCookieGate；Config() CookieConfig；SetNow(now time.Time)；Issue(clientAddr, clientCookie string) (CookieGrant, error)；Verify(req CookieRequest) (CookieVerdict, error)；RotateSecret() int；BadCount(clientAddr string) int；QuarantineUntil(clientAddr string) (time.Time, bool)；SweepExpired() int；Stats() CookieStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 签发要求来源地址与调用方 Cookie 都非空白；任一为空白返回 ErrInvalidRequest，签发的服务端 Cookie 必须绑定这两项与当前密钥纪元。
2. 服务端 Cookie 首次签发时记录签发时刻与到期时刻；验证成功返回有效，同时给出建议刷新时刻与绝对到期时刻。
3. 验证先看来源是否处于隔离；隔离期内的请求即使携带完全正确的 Cookie 也只返回 quarantined，不放行。
4. 未知服务端 Cookie、来源地址不符或调用方 Cookie 不符都返回 invalid，并按被呈现的来源累计连续坏 Cookie 计数。
5. 服务端 Cookie 到达或超过到期时刻返回 expired；到期不按坏 Cookie 处理，也不触发隔离。
6. 签发后经过一半生存时间，验证返回 refresh 但仍按有效处理；刷新结论不会延长原 Cookie 的到期时刻。
7. 密钥轮换把当前纪元加一，并保留上一纪元一个重叠窗口；重叠窗口内旧纪元 Cookie 仍返回有效，新签发的 Cookie 使用新纪元。
8. 重叠窗口结束后旧纪元 Cookie 返回 expired，不返回 invalid；纪元落后超过一代的记录同样按过期处理。
9. 连续坏 Cookie 计数达到预算时立即给该来源设置隔离截止时刻；隔离期间不再接受该来源的任何验证请求，隔离到期后计数从零开始。
10. 一次完全正确的验证会把该来源的连续坏计数清零；坏计数只统计未知 Cookie 与绑定不符，不统计过期或旧纪元。
11. 清扫只回收到期时刻加重叠窗口已过、或纪元落后超过一代且重叠已过的记录；清扫后同一 Cookie 再验证按未知 Cookie 处理。
12. 并发验证、签发、轮换与清扫必须原子结算；快照保存纪元、轮换重叠截止、全部记录、坏计数与隔离状态，恢复后计数与隔离继续有效；畸形快照拒绝且不改变现状态。

硬约束：并发与原子计数、每来源坏 Cookie 预算与隔离、密钥纪元重叠、快照与恢复。

验收：交回 dns_cookie_gate.go 与配套行为测试，核对地址或调用方 Cookie 变化时的绑定拒绝、轮换重叠期与隔离触发；本地完整测试运行必须全部通过，不得改测试、跳过或按固定输入写死。

## 运行方式

```bash
go test ./...
```
