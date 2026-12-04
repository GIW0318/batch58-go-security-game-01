// Command kernel-module-evidence reproduces the four acceptance evidence
// groups for the kernel module arbiter:
//  1. two concurrent commits of the same module -> exactly one winner;
//  2. commit with an unloaded dependency -> ErrDependencyMissing;
//  3. unload blocked by a lease, then the in-use count changes on release;
//  4. load set before/after restoring a corrupted snapshot.
//
// Run with: go run ./examples/kernel-module-evidence
package main

import (
	"errors"
	"fmt"
	"sync"
	"time"

	task "gsb/batch58-go-safety-sys-03"
)

var evidenceNow = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

func evidenceConfig() task.ModuleArbiterConfig {
	return task.ModuleArbiterConfig{
		MaxLoaded:          8,
		ApprovalTTL:        10 * time.Minute,
		MaxDependencyDepth: 3,
		TrustedSigners:     []string{"signer-a"},
	}
}

func evidenceRequest(name string, deps ...string) task.ModuleRequest {
	return task.ModuleRequest{
		Name:       name,
		Version:    "1.0.0",
		DependsOn:  deps,
		Parameters: map[string]string{"mode": "safe"},
		Signature:  "sig-" + name,
		Signer:     "signer-a",
		SignedAt:   evidenceNow.Add(-time.Minute),
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func printLoadSet(label string, a *task.KernelModuleArbiter) {
	modules := a.LoadedModules()
	fmt.Printf("  %s: LoadedCount=%d\n", label, len(modules))
	for _, module := range modules {
		fmt.Printf("    - name=%-8s version=%s generation=%d deps=%v signer=%s uses=%d parameters=%v\n",
			module.Name, module.Version, module.Generation, module.DependsOn,
			module.Signer, module.Uses, module.Parameters)
	}
}

func evidenceConcurrentCommits() {
	fmt.Println("================ 证据1：同一模块两次并发提交 ================")
	a := task.NewKernelModuleArbiter(evidenceConfig())
	a.SetNow(evidenceNow)
	_, err := a.Request(evidenceRequest("alpha"))
	must(err)

	const workers = 2
	var wg sync.WaitGroup
	start := make(chan struct{})
	records := make([]task.ModuleRecord, workers)
	commitErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			records[index], commitErrs[index] = a.Commit("alpha")
		}(i)
	}
	close(start)
	wg.Wait()

	winners := 0
	for i := 0; i < workers; i++ {
		if commitErrs[i] == nil {
			winners++
			fmt.Printf("  并发提交 #%d: 成功 -> name=%s generation=%d version=%s signer=%s parameters=%v\n",
				i+1, records[i].Name, records[i].Generation, records[i].Version,
				records[i].Signer, records[i].Parameters)
		} else {
			fmt.Printf("  并发提交 #%d: 被拒 -> %v (errors.Is(ErrModuleLoaded)=%v)\n",
				i+1, commitErrs[i], errors.Is(commitErrs[i], task.ErrModuleLoaded))
		}
	}
	lookup, ok := a.Lookup("alpha")
	fmt.Printf("  汇总: 成功数=%d (期望1) LoadedCount=%d ApprovalCount=%d Lookup=%v generation=%d\n",
		winners, a.LoadedCount(), a.ApprovalCount(), ok, lookup.Generation)

	fmt.Println("  -- 附：同一模块两次请求携带不同参数，后一次替换前一次审批 --")
	b := task.NewKernelModuleArbiter(evidenceConfig())
	b.SetNow(evidenceNow)
	first := evidenceRequest("dup")
	first.Parameters = map[string]string{"mode": "first-params"}
	must(func() error { _, err := b.Request(first); return err }())
	second := evidenceRequest("dup")
	second.Parameters = map[string]string{"mode": "second-params"}
	decision, err := b.Request(second)
	must(err)
	fmt.Printf("  第二次 Request 决策: status=%s expiresAt=%s ApprovalCount=%d\n",
		decision.Status, decision.ExpiresAt.Format(time.RFC3339), b.ApprovalCount())
	record, err := b.Commit("dup")
	must(err)
	fmt.Printf("  Commit 载入唯一记录: generation=%d mode=%q (期望 second-params) LoadedCount=%d\n",
		record.Generation, record.Parameters["mode"], b.LoadedCount())
	_, err = b.Commit("dup")
	fmt.Printf("  对已载入模块再次 Commit: %v (errors.Is(ErrModuleLoaded)=%v)\n",
		err, errors.Is(err, task.ErrModuleLoaded))
	fmt.Println()
}

func evidenceMissingDependency() {
	fmt.Println("================ 证据2：依赖未装载时提交被拒 ================")
	a := task.NewKernelModuleArbiter(evidenceConfig())
	a.SetNow(evidenceNow)
	decision, err := a.Request(evidenceRequest("demo", "dep-a"))
	must(err)
	fmt.Printf("  Request(demo, depends=[dep-a]) 校验通过并生成审批: status=%s expiresAt=%s\n",
		decision.Status, decision.ExpiresAt.Format(time.RFC3339))
	fmt.Printf("  提交前: ApprovalCount=%d LoadedCount=%d\n", a.ApprovalCount(), a.LoadedCount())
	_, err = a.Commit("demo")
	fmt.Printf("  Commit(demo) 返回错误: %v\n", err)
	fmt.Printf("  错误码核对: errors.Is(err, ErrDependencyMissing)=%v\n",
		errors.Is(err, task.ErrDependencyMissing))
	fmt.Printf("  失败后状态: ApprovalCount=%d (审批未消耗) LoadedCount=%d\n",
		a.ApprovalCount(), a.LoadedCount())

	fmt.Println("  -- 补齐依赖后再次提交（同一审批仍有效） --")
	must(func() error { _, err := a.Request(evidenceRequest("dep-a")); return err }())
	_, err = a.Commit("dep-a")
	must(err)
	record, err := a.Commit("demo")
	must(err)
	fmt.Printf("  dep-a 载入后 Commit(demo) 成功: generation=%d depends=%v signer=%s\n",
		record.Generation, record.DependsOn, record.Signer)
	fmt.Printf("  最终: LoadedCount=%d ApprovalCount=%d\n", a.LoadedCount(), a.ApprovalCount())
	fmt.Println()
}

func evidenceUnloadLease() {
	fmt.Println("================ 证据3：卸载受阻后释放租约的计数变化 ================")
	a := task.NewKernelModuleArbiter(evidenceConfig())
	a.SetNow(evidenceNow)
	must(func() error { _, err := a.Request(evidenceRequest("alpha")); return err }())
	_, err := a.Commit("alpha")
	must(err)

	lease, err := a.AcquireUse("alpha")
	must(err)
	fmt.Printf("  AcquireUse(alpha): leaseID=%s module=%s generation=%d acquiredAt=%s\n",
		lease.LeaseID, lease.Module, lease.Generation, lease.AcquiredAt.Format(time.RFC3339))
	fmt.Printf("  租约签发后 InUseCount(alpha)=%d LoadedCount=%d\n",
		a.InUseCount("alpha"), a.LoadedCount())

	err = a.Unload("alpha")
	fmt.Printf("  带租约 Unload(alpha): %v (errors.Is(ErrModuleInUse)=%v)\n",
		err, errors.Is(err, task.ErrModuleInUse))
	fmt.Printf("  受阻后状态不变: InUseCount(alpha)=%d LoadedCount=%d\n",
		a.InUseCount("alpha"), a.LoadedCount())

	must(a.ReleaseUse(lease.LeaseID))
	fmt.Printf("  ReleaseUse(%s) 成功\n", lease.LeaseID)
	fmt.Printf("  释放后计数变化: InUseCount(alpha)=%d (1 -> 0) LoadedCount=%d\n",
		a.InUseCount("alpha"), a.LoadedCount())

	err = a.ReleaseUse(lease.LeaseID)
	fmt.Printf("  重复 ReleaseUse 同一租约: %v (errors.Is(ErrLeaseStale)=%v)，计数仍为 %d\n",
		err, errors.Is(err, task.ErrLeaseStale), a.InUseCount("alpha"))

	must(a.Unload("alpha"))
	_, ok := a.Lookup("alpha")
	fmt.Printf("  租约清零后 Unload(alpha) 成功: LoadedCount=%d Lookup(alpha)=%v\n",
		a.LoadedCount(), ok)
	fmt.Println()
}

func evidenceSnapshotCorruption() {
	fmt.Println("================ 证据4：损坏快照恢复前后的载入集合 ================")
	source := task.NewKernelModuleArbiter(evidenceConfig())
	source.SetNow(evidenceNow)
	must(func() error { _, err := source.Request(evidenceRequest("base")); return err }())
	_, err := source.Commit("base")
	must(err)
	must(func() error { _, err := source.Request(evidenceRequest("middle", "base")); return err }())
	_, err = source.Commit("middle")
	must(err)
	restoredLease, err := source.AcquireUse("middle")
	must(err)

	fmt.Println("  [源 arbiter] 生成快照前的载入集合:")
	printLoadSet("快照前", source)
	data, err := source.Snapshot()
	must(err)
	fmt.Printf("  快照字节数=%d，格式前缀=%s\n", len(data), snapshotPrefix(data))

	target := task.NewKernelModuleArbiter(evidenceConfig())
	target.SetNow(evidenceNow)
	must(func() error { _, err := target.Request(evidenceRequest("existing")); return err }())
	_, err = target.Commit("existing")
	must(err)
	fmt.Println("  [目标 arbiter] 损坏恢复前的载入集合（已有状态）:")
	printLoadSet("损坏恢复前", target)

	err = target.Restore([]byte("not-a-snapshot"))
	fmt.Printf("  Restore(垃圾载荷): %v (errors.Is(ErrBadSnapshot)=%v)\n",
		err, errors.Is(err, task.ErrBadSnapshot))
	fmt.Println("  [目标 arbiter] 损坏恢复失败后的载入集合（必须与恢复前一致）:")
	printLoadSet("损坏恢复后", target)

	must(target.Restore(data))
	fmt.Println("  Restore(合法快照) 整体替换成功，目标载入集合变为:")
	printLoadSet("合法恢复后", target)
	if err := target.ReleaseUse(restoredLease.LeaseID); err != nil {
		panic(fmt.Sprintf("restored lease release failed: %v", err))
	}
	fmt.Printf("  快照中的租约 %s 可在恢复后释放: InUseCount(middle)=%d\n",
		restoredLease.LeaseID, target.InUseCount("middle"))

	tampered := append([]byte(nil), data...)
	tampered[len(tampered)-10] ^= 0xFF
	err = target.Restore(tampered)
	fmt.Printf("  Restore(翻转 1 字节的快照): %v (errors.Is(ErrBadSnapshot)=%v)\n",
		err, errors.Is(err, task.ErrBadSnapshot))
	printLoadSet("字节损坏恢复失败后", target)

	truncated := data[:len(data)*3/4]
	err = target.Restore(truncated)
	fmt.Printf("  Restore(截断到 3/4 的快照): %v (errors.Is(ErrBadSnapshot)=%v)\n",
		err, errors.Is(err, task.ErrBadSnapshot))
	printLoadSet("截断恢复失败后", target)
	fmt.Println()
}

func snapshotPrefix(data []byte) string {
	const limit = 48
	if len(data) <= limit {
		return string(data)
	}
	return string(data[:limit]) + "..."
}

func main() {
	fmt.Println("KernelModuleArbiter 验收证据复跑（逻辑时钟", evidenceNow.Format(time.RFC3339), "）")
	fmt.Println()
	evidenceConcurrentCommits()
	evidenceMissingDependency()
	evidenceUnloadLease()
	evidenceSnapshotCorruption()
	fmt.Println("全部证据场景执行完成。")
}
