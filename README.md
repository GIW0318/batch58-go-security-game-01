# batch58-go-safety-auth-03

模块路径：`gsb/batch58-go-safety-auth-03`
包名：`task`
实现文件：`ssh_cert_authority.go`
用例目录：`tests/`

## 题面

边缘节点收到一张仍在有效时长内、但已经被吊销的短期登录证书，却仍然放行；同一张申请单被重复提交后，签出了两张证书编号不同的证书，审计记录里出现两条互不相认的凭据。请在模块 `gsb/batch58-go-safety-auth-03` 的文件 `ssh_cert_authority.go` 中实现包名 `task`、核心类型 `SshCertAuthority` 的用户证书签发机构，负责角色主体授权、证书编号分配、证书校验与按证书编号吊销。

公开接口：`NewSshCertAuthority(cfg CertAuthorityConfig) *SshCertAuthority`、`Config() CertAuthorityConfig`、`SetNow(now time.Time)`、`RegisterRole(role string, principals []string) error`、`Issue(req CertRequest) (Certificate, error)`、`Verify(cert Certificate) error`、`Revoke(serial uint64, reason string) error`、`Lookup(serial uint64) (Certificate, bool)`、`IssuedCount() int`、`ActiveCount() int`、`SweepExpired() int`、`Stats() AuthorityStats`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error`。

行为与边界：
1. 申请号、角色、主体、密钥标识都非空；角色必须已登记，主体必须在该角色的允许列表内，否则分别返回 `ErrInvalidRequest`、`ErrUnknownRole`、`ErrPrincipalNotAllowed`。
2. 有效时长必须大于零且不超过配置上限，否则返回 `ErrInvalidTTL`；签发时刻取模块时钟，到期时刻等于签发时刻加有效时长。
3. 关键选项只允许配置白名单内的键，值不能为空白；扩展只允许白名单内的名称；越界分别返回 `ErrUnsupportedOption`、`ErrUnsupportedExtension`。
4. 申请号全库唯一；重复申请返回已签发的那张证书并带 `ErrDuplicateRequest`，不分配新证书编号、不新增记录；重复申请不得因密钥标识不同而视为新申请。
5. 证书编号从 1 起单调递增，签发失败不消耗证书编号；证书编号空间用尽返回 `ErrSerialExhausted`，不回绕、不复用；签发失败返回后序列水位不变。
6. 未过期且未吊销的证书数达到配置上限时拒绝新签发，返回 `ErrCertificateLimit`；已吊销或已过期的证书不占该名额。
7. 吊销必须给出非空原因；未知证书编号返回 `ErrCertNotFound`，已吊销返回 `ErrAlreadyRevoked` 且不覆盖首次吊销时间与原因，已过期返回 `ErrCertExpired`。
8. 校验先按证书编号找记录，再比对申请号、角色、主体和密钥标识，任一不符返回 `ErrCertificateMismatch`；记录已吊销返回 `ErrCertRevoked`，已到期返回 `ErrCertExpired`。
9. 校验还要以当前角色主体列表为准：签发后角色主体被收窄，已签发证书同样返回 `ErrPrincipalNotAllowed`。
10. 清扫把到期的已签发证书转为已过期并返回条数；已吊销证书不参与清扫。
11. 统计给出总记录数、已吊销数、已过期数、活跃数与下一证书编号；活跃只计未吊销且未到期。
12. 快照保存全部记录、角色主体列表与下一证书编号；恢复后已吊销仍吊销、下一张证书继续用后续证书编号；损坏或空快照返回 `ErrBadSnapshot` 且状态不变。

硬约束：同一申请号的重复签发与证书编号分配必须在同一步内完成（并发/原子）；申请号唯一、证书编号单调且签发失败不跳号（幂等/顺序）；活跃证书数与证书编号空间受上限约束（上限/预算）；快照恢复保留吊销结论与序列水位（快照/恢复）。

验收：交付时并排给出同一申请号两次签发请求的证书编号，以及吊销前后同一张证书的校验结论；再给出角色主体收窄后旧证书的校验结果。验收以同一申请号两次签发的证书编号与主体收窄后的校验结论为准。

## 运行方式

```bash
go test ./...
```
