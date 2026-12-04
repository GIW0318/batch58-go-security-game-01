# batch58-go-safety-auth-13

模块路径：`gsb/batch58-go-safety-auth-13`
包名：`task`
实现文件：`email_change_ceremony.go`
用例目录：`tests/`

## 题面

账号换绑邮箱的认证凭据时出现过只确认旧地址就改掉主邮箱、并发确认生成两次提交，以及旧地址冷却未结束就被另一个账号占用的情况。范围是 gsb/batch58-go-safety-auth-13 的 email_change_ceremony.go，包名 task，核心类型 EmailChangeCeremony，负责账号地址登记、换绑申请、两侧证明、原子提交与旧地址退役别名。错误统一用 ErrInvalidRequest、ErrPendingExists、ErrEmailInUse、ErrGrantNotFound、ErrGrantClosed、ErrGrantExpired、ErrGrantLocked、ErrProofMismatch、ErrBadSnapshot。

公开接口：NewEmailChangeCeremony(cfg ChangeConfig) *EmailChangeCeremony；Config() ChangeConfig；SetNow(now time.Time)；RegisterAccount(accountID, email string) error；Request(input ChangeRequestInput) (ChangeIssued, error)；Confirm(proof ChangeProof) (ChangeGrant, error)；Lookup(grantID string) (ChangeGrant, bool)；Cancel(grantID string) error；CurrentEmail(accountID string) (string, bool)；AliasState(email string) (AliasRecord, bool)；PendingForAccount(accountID string) int；SweepExpired() int；Stats() ChangeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 账号编号与邮箱按去空白、转小写后的值登记；账号编号为空、邮箱缺少单一 @ 或本地部分与域名为空都按无效请求拒绝，同一账号不能重复登记。
2. 一个邮箱在任一时刻只能属于一个当前账号；登记与申请都要检查当前归属，已被占用的地址返回 ErrEmailInUse。
3. 换绑申请必须携带该账号当前的旧邮箱；旧邮箱不匹配、新旧邮箱相同或新邮箱格式非法都拒绝，且不产生申请记录。
4. 同一账号同一时刻只允许一个待确认申请；已有待确认申请时再次申请返回 ErrPendingExists，不能用新申请顶掉旧申请。
5. 受理时生成新旧两侧的一次性证明码，申请记录进入待确认并占住新邮箱；其他账号不能申请同一个新邮箱，已进入退役冷却的旧地址也不能被登记或申请。
6. 两侧证明可以任意顺序提交，只有两侧都确认才提交换绑；只确认一侧时账号主邮箱保持不变，申请仍是待确认。
7. 同一侧重复提交正确证明是幂等的，不增加尝试次数也不重复提交；证明中的侧别未知、证明码为空白或邮箱与所确认侧不符都要拒绝。
8. 证明码错误累计到上限时，申请转入锁定并返回锁定错误，尝试次数保留在上限值；锁定后的申请不得再被任何证明推进。
9. 确认时刻达到或超过确认截止时刻，申请转为已过期并返回过期错误；过期申请不改变账号主邮箱，也不再把新邮箱算作占用。
10. 提交换绑是单次原子动作：账号主邮箱切到新地址，旧地址登记为退役别名并带有冷却截止时刻，冷却结束后别名自动消失且该地址可被重新登记或申请；同一申请的并发确认只能有一次提交，其余返回已关闭。
11. 取消只作用于待确认申请并释放新邮箱占用；过期清扫只把超过截止时刻的待确认申请转为已过期并释放占用，重复清扫幂等。
12. 快照保存当前地址、退役别名、全部申请与证明码；恢复后待确认申请的已确认侧、别名冷却与主邮箱都要延续；畸形快照拒绝且不改变现状态。

硬约束：并发与原子提交、幂等确认、快照与恢复、每账号单待确认上限。

验收：交回 email_change_ceremony.go 与配套行为测试，核对双向确认的提交次数、旧邮箱别名冷却与并发确认的单胜者结果；本地完整测试运行必须全部通过，不得改测试、跳过或按固定输入写死。

## 运行方式

```bash
go test ./...
```
