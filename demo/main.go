// Command demo reproduces the channel-bed remapper scenario from the
// batch58-go-game-av-05 brief. Every number below is computed through the
// public task.ChannelBedRemapper API from the registrations and frame
// numbers declared in this file; nothing is hard-coded as a result.
//
// Run:
//
//	go run ./demo
//	go run -race ./demo
package main

import (
	"errors"
	"fmt"
	"os"
	"sync"

	task "gsb/batch58-go-game-av-05"
)

var failed bool

func check(ok bool, format string, args ...any) {
	if ok {
		fmt.Printf("  [PASS] "+format+"\n", args...)
		return
	}
	failed = true
	fmt.Printf("  [FAIL] "+format+"\n", args...)
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "unexpected error: %v\n", err)
		os.Exit(1)
	}
}

// contributions applies the published formula floor(level*weight/1000)
// for one source by reading its registered rule back from the remapper.
func contributions(r *task.ChannelBedRemapper, spec task.SourceSpec) (map[string]int64, error) {
	rule, ok := r.Downmix(spec.Rule)
	if !ok {
		return nil, fmt.Errorf("rule %q not registered", spec.Rule)
	}
	out := make(map[string]int64)
	for _, cell := range rule.Cells {
		level := spec.Levels[cell.From]
		out[cell.To] += level * cell.Weight / 1000
	}
	return out, nil
}

func printChannelRow(label string, channels []string, totals map[string]int64) {
	fmt.Printf("    %-10s", label)
	for _, ch := range channels {
		fmt.Printf(" %s=%-6d", ch, totals[ch])
	}
	fmt.Println()
}

func main() {
	cfg := task.RemapConfig{MaxSources: 16, PeakLimit: 2000}
	r := task.NewChannelBedRemapper(cfg)

	fmt.Println("== 1. 登记声道布局 ==")
	must(r.RegisterLayout("surround", []string{"FL", "FR", "C", "LFE", "Ls", "Rs"}))
	must(r.RegisterLayout("stereo", []string{"L", "R"}))
	must(r.RegisterLayout("stereo21", []string{"L", "R", "LFE"}))
	fmt.Println("  layouts: surround(FL,FR,C,LFE,Ls,Rs) / stereo(L,R) / stereo21(L,R,LFE)")

	fmt.Println("== 2. 登记下混表 ==")
	must(r.RegisterDownmix(task.DownmixRule{
		ID: "sur-identity", From: "surround", To: "surround",
		Cells: []task.DownmixCell{
			{From: "FL", To: "FL", Weight: 1000},
			{From: "FR", To: "FR", Weight: 1000},
			{From: "C", To: "C", Weight: 1000},
			{From: "LFE", To: "LFE", Weight: 1000},
			{From: "Ls", To: "Ls", Weight: 1000},
			{From: "Rs", To: "Rs", Weight: 1000},
		},
	}))
	must(r.RegisterDownmix(task.DownmixRule{
		ID: "sur-to-stereo", From: "surround", To: "stereo",
		Cells: []task.DownmixCell{
			{From: "FL", To: "L", Weight: 1000},
			{From: "FR", To: "R", Weight: 1000},
			{From: "C", To: "L", Weight: 600},
			{From: "C", To: "R", Weight: 400},
			{From: "Ls", To: "L", Weight: 500},
			{From: "Rs", To: "R", Weight: 500},
			// 目标 stereo 没有 LFE：刻意不登记 LFE 单元，超低音整路丢弃，
			// 绝不并入 L/R（修复“LFE 被重复计入左右两路”）。
		},
	}))
	must(r.RegisterDownmix(task.DownmixRule{
		ID: "sur-to-21", From: "surround", To: "stereo21",
		Cells: []task.DownmixCell{
			{From: "FL", To: "L", Weight: 1000},
			{From: "FR", To: "R", Weight: 1000},
			{From: "C", To: "L", Weight: 600},
			{From: "C", To: "R", Weight: 400},
			{From: "LFE", To: "LFE", Weight: 1000},
		},
	}))
	fmt.Println("  rules: sur-identity / sur-to-stereo (无 LFE 单元) / sur-to-21 (LFE->LFE)")

	fmt.Println("== 3. 目标声床帧序排期（严格递增） ==")
	must(r.SetTargetLayout("surround", 1)) // 帧 1..119：环绕声床
	must(r.SetTargetLayout("stereo", 120)) // 帧 120 起：立体声输出，段落交界帧
	fmt.Println("  schedule: surround@1, stereo@120  (边界帧 = 120)")

	fmt.Println("== 4. 登记声源与生效区间 ==")
	cohortA := []task.SourceSpec{
		{ID: "cin-dlg", Layout: "surround", Rule: "sur-identity",
			Levels: map[string]int64{"C": 900}, ActiveFrom: 1},
		{ID: "cin-mus", Layout: "surround", Rule: "sur-identity",
			Levels: map[string]int64{"FL": 300, "FR": 300, "C": 120, "LFE": 500, "Ls": 200, "Rs": 200}, ActiveFrom: 1},
		{ID: "cin-fx", Layout: "surround", Rule: "sur-identity",
			Levels: map[string]int64{"FL": 150, "FR": 150, "LFE": 200, "Ls": 400, "Rs": 400}, ActiveFrom: 1},
	}
	for _, spec := range cohortA {
		must(r.AddSource(spec))
	}
	for _, id := range []string{"cin-dlg", "cin-mus", "cin-fx"} {
		must(r.RemoveSource(id, 120)) // [1,120) 生效，边界帧不含
	}
	cohortB := []task.SourceSpec{
		{ID: "st-dlg", Layout: "surround", Rule: "sur-to-stereo",
			Levels: map[string]int64{"C": 1000}, ActiveFrom: 120}, // 对白：C 经 600/400 分到 L/R，不再整段消失
		{ID: "st-mus", Layout: "surround", Rule: "sur-to-stereo",
			Levels: map[string]int64{"FL": 300, "FR": 300, "C": 120, "LFE": 500, "Ls": 200, "Rs": 200}, ActiveFrom: 120},
		{ID: "st-fx", Layout: "surround", Rule: "sur-to-stereo",
			Levels: map[string]int64{"FL": 150, "FR": 150, "LFE": 200, "Ls": 400, "Rs": 400}, ActiveFrom: 120},
	}
	for _, spec := range cohortB {
		must(r.AddSource(spec))
	}
	fmt.Println("  切换前队列 cin-dlg/cin-mus/cin-fx: ActiveFrom=1, RemoveAt=120, 表 sur-identity")
	fmt.Println("  切换后队列 st-dlg/st-mus/st-fx: ActiveFrom=120, 表 sur-to-stereo")

	// ---- 切换前一帧：119 ----
	fmt.Println()
	fmt.Println("== 5. 切换前一帧 PlanFrame(119)：环绕声床 ==")
	target119, err := r.TargetAt(119)
	must(err)
	plan119, err := r.PlanFrame(119)
	must(err)
	layout119, _ := r.Layout(target119)
	fmt.Printf("  TargetAt(119)=%s ; PlanFrame(119).Target=%s\n", target119, plan119.Target)
	fmt.Printf("  纳入计划声源(编号升序): %v\n", plan119.Sources)
	printChannelRow("合并合计", layout119, plan119.Channels)
	check(plan119.Target == "surround", "帧119 目标声床为 surround")
	check(fmt.Sprint(plan119.Sources) == "[cin-dlg cin-fx cin-mus]", "帧119 声源清单为 [cin-dlg cin-fx cin-mus]，实际 %v", plan119.Sources)
	check(plan119.Channels["C"] == 1020 && plan119.Channels["LFE"] == 700, "帧119 逐声道合计 C=1020 LFE=700，实际 C=%d LFE=%d", plan119.Channels["C"], plan119.Channels["LFE"])

	// ---- 切换后一帧：120 ----
	fmt.Println()
	fmt.Println("== 6. 切换后一帧 PlanFrame(120)：立体声床（多声源合并前后） ==")
	target120, err := r.TargetAt(120)
	must(err)
	fmt.Printf("  TargetAt(120)=%s\n", target120)
	mergedBefore := map[string]int64{"L": 0, "R": 0}
	orderedB := append([]task.SourceSpec(nil), cohortB...)
	sortSpecsByID(orderedB)
	for _, spec := range orderedB {
		contrib, err := contributions(r, spec)
		must(err)
		lfeNote := ""
		if spec.Levels["LFE"] > 0 {
			lfeNote = fmt.Sprintf(" (LFE 电平 %d 无目标单元, 整路丢弃)", spec.Levels["LFE"])
		}
		fmt.Printf("  合并前 %-7s 电平=%-72s -> L=%-5d R=%-5d%s\n",
			spec.ID, fmtLevels(spec.Levels), contrib["L"], contrib["R"], lfeNote)
		mergedBefore["L"] += contrib["L"]
		mergedBefore["R"] += contrib["R"]
	}
	plan120, err := r.PlanFrame(120)
	must(err)
	stereo, _ := r.Layout("stereo")
	fmt.Printf("  合并后 PlanFrame(120).Sources(编号升序): %v\n", plan120.Sources)
	printChannelRow("模块合计", stereo, plan120.Channels)
	fmt.Printf("  手工逐源相加复核: L=%d R=%d\n", mergedBefore["L"], mergedBefore["R"])
	check(fmt.Sprint(plan120.Sources) == "[st-dlg st-fx st-mus]", "帧120 声源清单为 [st-dlg st-fx st-mus]，实际 %v", plan120.Sources)
	check(plan120.Channels["L"] == 1422 && plan120.Channels["R"] == 1198, "帧120 合并合计 L=1422 R=1198，实际 L=%d R=%d", plan120.Channels["L"], plan120.Channels["R"])
	check(mergedBefore["L"] == plan120.Channels["L"] && mergedBefore["R"] == plan120.Channels["R"], "逐源贡献之和与 PlanFrame 完全一致")
	check(plan120.Channels["L"] <= cfg.PeakLimit && plan120.Channels["R"] <= cfg.PeakLimit, "帧120 未越过峰值预算 %d", cfg.PeakLimit)

	// ---- 历史帧重放：切换不得改写帧 119 的结论 ----
	fmt.Println()
	fmt.Println("== 7. 帧序历史重放（切换后再次请求帧 119） ==")
	replay119, err := r.PlanFrame(119)
	must(err)
	fmt.Printf("  PlanFrame(119) 重放: Target=%s Sources=%v Channels=%v\n", replay119.Target, replay119.Sources, replay119.Channels)
	check(replay119.Target == plan119.Target && fmt.Sprint(replay119.Sources) == fmt.Sprint(plan119.Sources) &&
		replay119.Channels["C"] == plan119.Channels["C"] && replay119.Channels["LFE"] == plan119.Channels["LFE"],
		"切换后历史帧 119 结论与切换前完全一致")
	active119, err := r.ActiveSources(119)
	must(err)
	active120, err := r.ActiveSources(120)
	must(err)
	fmt.Printf("  ActiveSources(119)=%v ; ActiveSources(120)=%v（仅按生效区间，不做表终点过滤）\n", active119, active120)

	// ---- 规则防护：LFE 并入 L 必须被拒绝 ----
	fmt.Println()
	fmt.Println("== 8. 非法下混单元与峰值预算防护 ==")
	badLFE := task.DownmixRule{
		ID: "bad-lfe-into-lr", From: "surround", To: "stereo",
		Cells: []task.DownmixCell{{From: "LFE", To: "L", Weight: 1000}},
	}
	err = r.RegisterDownmix(badLFE)
	check(errors.Is(err, task.ErrInvalidRule), "LFE->L 单元被拒绝: %v", err)

	guard := task.NewChannelBedRemapper(task.RemapConfig{MaxSources: 4, PeakLimit: 1000})
	must(guard.RegisterLayout("ch", []string{"L"}))
	must(guard.RegisterDownmix(task.DownmixRule{ID: "id", From: "ch", To: "ch", Cells: []task.DownmixCell{{From: "L", To: "L", Weight: 1000}}}))
	must(guard.SetTargetLayout("ch", 1))
	must(guard.AddSource(task.SourceSpec{ID: "s1", Layout: "ch", Rule: "id", Levels: map[string]int64{"L": 1000}, ActiveFrom: 1}))
	boundary, err := guard.PlanFrame(2)
	must(err)
	check(boundary.Channels["L"] == 1000, "合计恰好等于预算 1000 视为通过，实际 %d", boundary.Channels["L"])
	must(guard.AddSource(task.SourceSpec{ID: "s2", Layout: "ch", Rule: "id", Levels: map[string]int64{"L": 1}, ActiveFrom: 1}))
	_, errPlan := guard.PlanFrame(2)
	_, errPeak := guard.PeakFor(2, "L")
	check(errors.Is(errPlan, task.ErrPeakExceeded) && errors.Is(errPeak, task.ErrPeakExceeded), "1001 越过预算时 PlanFrame/PeakFor 均返回 ErrPeakExceeded")
	must(guard.RemoveSource("s2", 5))
	after, err := guard.PlanFrame(5)
	must(err)
	check(after.Channels["L"] == 1000, "移除越限声源后帧5 合计恢复为 1000，实际 %d", after.Channels["L"])

	// ---- 快照/恢复：整份替换且历史排期保留 ----
	fmt.Println()
	fmt.Println("== 9. Snapshot/Restore 往返 ==")
	snap, err := r.Snapshot()
	must(err)
	restored := task.NewChannelBedRemapper(cfg)
	must(restored.Restore(snap))
	p120r, err := restored.PlanFrame(120)
	must(err)
	p119r, err := restored.PlanFrame(119)
	must(err)
	check(p120r.Channels["L"] == plan120.Channels["L"] && p120r.Channels["R"] == plan120.Channels["R"] &&
		fmt.Sprint(p120r.Sources) == fmt.Sprint(plan120.Sources), "恢复后帧120 计划不变 (L=%d R=%d %v)", p120r.Channels["L"], p120r.Channels["R"], p120r.Sources)
	check(p119r.Target == "surround" && fmt.Sprint(p119r.Sources) == "[cin-dlg cin-fx cin-mus]", "恢复后帧119 历史排期与声源区间仍可重放: %v", p119r.Sources)
	stats := restored.Stats()
	check(stats.Layouts == 3 && stats.Rules == 3 && stats.Sources == 6, "恢复后计数 Layouts=3 Rules=3 Sources=6，实际 %+v", stats)
	fmt.Printf("  快照大小 %d 字节（JSON，含布局/规则/声源/移除帧/目标时间线）\n", len(snap))

	// ---- 并发只读冒烟（配合 go run -race 验证互斥） ----
	fmt.Println()
	fmt.Println("== 10. 并发读取冒烟 ==")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				frame := uint64(1 + i%120)
				if _, err := r.PlanFrame(frame); err != nil {
					fmt.Fprintf(os.Stderr, "concurrent PlanFrame(%d): %v\n", frame, err)
					failed = true
					return
				}
				if _, err := r.Snapshot(); err != nil {
					fmt.Fprintf(os.Stderr, "concurrent Snapshot: %v\n", err)
					failed = true
					return
				}
			}
		}()
	}
	wg.Wait()
	check(!failed, "8 个 goroutine 并发 PlanFrame/Snapshot 无错误（race 检测请用 go run -race ./demo）")

	fmt.Println()
	if failed {
		fmt.Println("DEMO RESULT: CHECKS FAILED")
		os.Exit(1)
	}
	fmt.Println("DEMO RESULT: ALL CHECKS PASSED — 数字均可由 demo/main.go 的登记与帧号复现")
}

func sortSpecsByID(specs []task.SourceSpec) {
	for i := 1; i < len(specs); i++ {
		for j := i; j > 0 && specs[j-1].ID > specs[j].ID; j-- {
			specs[j-1], specs[j] = specs[j], specs[j-1]
		}
	}
}

func fmtLevels(levels map[string]int64) string {
	keys := make([]string, 0, len(levels))
	for k := range levels {
		keys = append(keys, k)
	}
	sortStrings(keys)
	out := ""
	for _, k := range keys {
		if out != "" {
			out += ", "
		}
		out += fmt.Sprintf("%s:%d", k, levels[k])
	}
	return "{" + out + "}"
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1] > s[j]; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}
