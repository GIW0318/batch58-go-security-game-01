# batch58-go-safety-vuln-09

模块路径：`gsb/batch58-go-safety-vuln-09`
包名：`task`
实现文件：`jwt_algorithm_gate.go`
用例目录：`tests/`

## 题面

令牌校验环节出现误收：头部写着 none 的令牌被当成无需验签的合法令牌，HS256 的令牌被拿 RSA 公钥去验证也通过了，kid 指向未登记或已吊销的密钥时解析器仍然给出可用密钥。这些问题在同一个校验入口上同时存在时，攻击者可以只改头部就绕过整套密钥策略，而正常令牌仍能通过，日志里看不出差别。排查时发现算法白名单、密钥族和 kid 解析各自为政，缺少统一的先后顺序。范围是 gsb/batch58-go-safety-vuln-09 的 jwt_algorithm_gate.go，核心类型是 JwtAlgorithmGate，负责签发方策略登记、签名密钥登记与轮换、令牌头部检查。公开接口如下：

NewJwtAlgorithmGate(cfg GateConfig) *JwtAlgorithmGate
Config() GateConfig
PutPolicy(policy IssuerPolicy) error
PolicyFor(issuer string) (IssuerPolicy, bool)
AddKey(key SigningKey) error
RotateIssuer(issuer string, policy IssuerPolicy, keys []SigningKey) error
RetireKey(issuer, kid string) error
RevokeKey(issuer, kid string) error
Inspect(issuer string, header TokenHeader) (Inspection, error)
KeyFor(issuer, kid string) (KeyRef, bool)
IssuerCount() int
KeyCount(issuer string) int
Stats() GateStats
Snapshot() ([]byte, error)
Restore(data []byte) error

GateConfig 含 MaxIssuers、MaxKeysPerIssuer；IssuerPolicy 含 Issuer、AllowedAlgorithms、RequireKid、AllowEmbeddedJWK、PinnedKeyURLs、KnownCrit；SigningKey 含 Issuer、Kid、Family、Status、Generation；TokenHeader 含 Algorithm、Kid、KeyURL、CertURL、EmbeddedJWK、Critical；KeyRef 含 Issuer、Kid、Family、Generation；Inspection 含 Issuer、Algorithm、Key；GateStats 含 Issuers、Keys、Inspections、Accepted、Rejected。

行为与边界：
1. PutPolicy 要求签发方非空、算法列表非空且不含重复项和 none、固定地址必须是 https，否则 ErrInvalidPolicy；新签发方超过 MaxIssuers 返回 ErrIssuerBudget，已有签发方替换不占新预算。
2. AddKey 要求签发方、kid 非空，密钥族只能是 RSA、EC、oct，世代大于零，否则 ErrInvalidKey；签发方没有策略返回 ErrIssuerUnknown。
3. 同一签发方同一 kid 的世代必须严格递增，否则 ErrKeyVersion；更高世代替换旧记录；签发方密钥总数超过 MaxKeysPerIssuer 返回 ErrKeyBudget。
4. Inspect 先确认签发方策略存在，再拒绝空算法和 none 算法，空算法返回 ErrBadHeader、none 返回 ErrAlgNone，然后核对算法白名单；顺序固定，先命中的错误先返回。
5. 头部带 EmbeddedJWK 且策略不允许时返回 ErrEmbeddedKey；KeyURL 或 CertURL 非空且不在固定地址列表时返回 ErrUntrustedKeyURL。
6. Critical 中任一参数不在 KnownCrit 内返回 ErrUnsupportedCrit。
7. RequireKid 为真且 kid 为空返回 ErrKidRequired；kid 含斜杠、反斜杠、点段或空白返回 ErrBadKid。
8. kid 指向未登记密钥返回 ErrKeyNotFound；密钥已退役返回 ErrKeyRetired，已吊销返回 ErrKeyRevoked。
9. 算法与密钥族必须匹配：RS256 和 PS256 只能配 RSA，ES256 只能配 EC，HS256 只能配 oct，否则 ErrKeyTypeMismatch。
10. 检查全部通过时返回签发方、算法与密钥引用，并累加接受计数；任一拒绝累加拒绝计数。
11. 已吊销的 kid 永久不可复活，提交更高世代也必须返回 ErrKeyRevoked；kid 为空时，只有签发方恰好一把可用密钥才允许解析，否则 ErrKidRequired。
12. RotateIssuer 先完整校验策略与整批密钥，任何一条非法则整批不生效；成功后原子替换。快照保留吊销、退役与世代，批量轮换失败时，旧策略和旧密钥必须原样保留，不能出现只换了一半的状态。Restore 对损坏内容、版本不符或重复 kid 返回 ErrBadSnapshot 并保持原状态。

硬约束：检查顺序固定，不能因字段组合短路到不同错误；同一密钥世代的并发登记只能成功一次；批量轮换全成或全不成；每签发方密钥数有硬上限；快照必须保留吊销与退役墓碑。接受与拒绝的计数必须与返回结果一致，重复检查同一头部不能改变密钥状态。并发登记、轮换与检查需互斥。

验收：交回 jwt_algorithm_gate.go 的实现与说明，保证既有验证程序全部通过，不得修改、跳过或按固定输入写死；只做本地实现，只依赖标准库。并说明检查顺序与墓碑保留方式。

## 运行方式

```bash
go test ./...
```
