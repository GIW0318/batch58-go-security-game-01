// Command demo reproduces the headline failure modes of the
// authenticator-counter guard and prints the side-by-side verdict of two
// identical concurrent assertions plus the Active/Quarantined count shift.
package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
	"unicode/utf8"

	guard "gsb/batch58-go-safety-auth-08"
)

func check(condition bool, format string, args ...any) {
	if !condition {
		fmt.Fprintf(os.Stderr, "demo invariant failed: "+format+"\n", args...)
		os.Exit(1)
	}
}

// displayWidth approximates terminal cell width: East Asian wide/full-width
// runes occupy two cells, everything else one.
func displayWidth(s string) int {
	width := 0
	for _, r := range s {
		if r == utf8.RuneError {
			width++
			continue
		}
		if r >= 0x1100 && (r <= 0x115F || r == 0x2329 || r == 0x232A ||
			(r >= 0x2E80 && r <= 0x303E) || (r >= 0x3041 && r <= 0x33FF) ||
			(r >= 0x3400 && r <= 0x4DBF) || (r >= 0x4E00 && r <= 0x9FFF) ||
			(r >= 0xA000 && r <= 0xA4CF) || (r >= 0xAC00 && r <= 0xD7A3) ||
			(r >= 0xF900 && r <= 0xFAFF) || (r >= 0xFE30 && r <= 0xFE4F) ||
			(r >= 0xFF00 && r <= 0xFF60) || (r >= 0xFFE0 && r <= 0xFFE6) ||
			(r >= 0x20000 && r <= 0x3FFFD)) {
			width += 2
		} else {
			width++
		}
	}
	return width
}

func padCell(s string, width int) string {
	padding := width - displayWidth(s)
	if padding <= 0 {
		return s
	}
	return s + stringsRepeat(padding)
}

func stringsRepeat(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}

// printTable renders a three-column side-by-side table with aligned cells.
func printTable(header [3]string, rows [][3]string) {
	widths := [3]int{}
	all := append([][3]string{header}, rows...)
	for _, row := range all {
		for col, cell := range row {
			if w := displayWidth(cell); w > widths[col] {
				widths[col] = w
			}
		}
	}
	render := func(row [3]string) {
		fmt.Printf("| %s | %s | %s |\n",
			padCell(row[0], widths[0]), padCell(row[1], widths[1]), padCell(row[2], widths[2]))
	}
	separator := func() {
		fmt.Print("+")
		for _, w := range widths {
			for i := 0; i < w+2; i++ {
				fmt.Print("-")
			}
			fmt.Print("+")
		}
		fmt.Println()
	}
	separator()
	render(header)
	separator()
	for _, row := range rows {
		render(row)
	}
	separator()
}

type attempt struct {
	worker  int
	verdict guard.AssertionVerdict
	err     error
}

func main() {
	clock := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	g := guard.NewAuthenticatorCounterGuard(guard.GuardConfig{MaxCredentialsPerUser: 2})
	g.SetNow(clock)

	reg, err := g.Register(guard.Registration{
		CredentialID:   "auth-demo-001",
		UserID:         "alice",
		RPID:           "login.example",
		Counter:        0,
		CounterCapable: true,
	})
	check(err == nil, "register failed: %v", err)

	fmt.Println("=== authenticator_counter_guard 交付演示 ===")
	fmt.Printf("时钟 SetNow=%s | 凭据 %s | user=%s | rpID=%s | 登记 Counter=%d | CounterCapable=%v\n\n",
		clock.Format(time.RFC3339), reg.CredentialID, reg.UserID, reg.RPID, reg.Counter, reg.CounterCapable)

	activeBefore := g.ActiveCount("alice")
	quarBefore := g.QuarantinedCount()
	totalBefore := g.CredentialCount()
	fmt.Printf("[隔离前] ActiveCount(alice)=%d  QuarantinedCount()=%d  CredentialCount()=%d\n",
		activeBefore, quarBefore, totalBefore)

	const workers = 2
	var release sync.WaitGroup
	release.Add(1)
	var wg sync.WaitGroup
	results := make(chan attempt, workers)
	for i := 1; i <= workers; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			release.Wait()
			verdict, authErr := g.Authenticate(guard.Assertion{
				CredentialID: reg.CredentialID,
				UserID:       reg.UserID,
				RPID:         reg.RPID,
				Counter:      2,
			})
			results <- attempt{worker: worker, verdict: verdict, err: authErr}
		}(i)
	}
	release.Done()
	wg.Wait()
	close(results)

	attempts := make([]attempt, 0, workers)
	for item := range results {
		attempts = append(attempts, item)
	}

	var winner, loser *attempt
	for i := range attempts {
		switch {
		case attempts[i].err == nil && attempts[i].verdict.Accepted:
			winner = &attempts[i]
		case errors.Is(attempts[i].err, guard.ErrCounterRegression):
			loser = &attempts[i]
		}
	}
	check(winner != nil && loser != nil, "expected exactly one winner and one regression, got %+v", attempts)

	fmt.Println("\n[并排结论] 同一凭据两次同计数断言（均上报 Counter=2，初始存储 Counter=0，并发同时放行）")
	printTable(
		[3]string{"对比维度", "断言 A · 唯一通过方", "断言 B · 回退隔离方"},
		[][3]string{
			{"调度 worker", fmt.Sprintf("#%d（先获得锁）", winner.worker), fmt.Sprintf("#%d（后获得锁）", loser.worker)},
			{"上报 Counter", "2", "2"},
			{"返回 error", "<nil>", "ErrCounterRegression"},
			{"Verdict.Accepted", fmt.Sprintf("%t", winner.verdict.Accepted), fmt.Sprintf("%t", loser.verdict.Accepted)},
			{"Verdict.Status", winner.verdict.Status, loser.verdict.Status},
			{"计数原子迁移", "0 < 2 严格递增，写入 Counter=2", "2 == 已存 2 判回退，回退值不写入"},
		},
	)

	final, ok := g.Lookup(reg.CredentialID)
	check(ok, "Lookup after race failed")
	activeAfter := g.ActiveCount("alice")
	quarAfter := g.QuarantinedCount()
	totalAfter := g.CredentialCount()

	fmt.Printf("\n[隔离后记录] Status=%s | Counter=%d | QuarantineReason=%q | QuarantinedAt=%s\n",
		final.Status, final.Counter, final.QuarantineReason, final.QuarantinedAt.Format(time.RFC3339))
	fmt.Printf("[隔离后计数] ActiveCount(alice)=%d  QuarantinedCount()=%d  CredentialCount()=%d\n",
		activeAfter, quarAfter, totalAfter)
	fmt.Printf("[计数变化] ActiveCount %d -> %d (%+d)；QuarantinedCount %d -> %d (%+d)\n",
		activeBefore, activeAfter, activeAfter-activeBefore,
		quarBefore, quarAfter, quarAfter-quarBefore)

	check(final.Status == guard.CredentialQuarantined && final.Counter == 2, "unexpected final record: %+v", final)
	check(activeBefore == 1 && activeAfter == 0, "ActiveCount transition mismatch: %d -> %d", activeBefore, activeAfter)
	check(quarBefore == 0 && quarAfter == 1, "QuarantinedCount transition mismatch: %d -> %d", quarBefore, quarAfter)
	check(totalBefore == 1 && totalAfter == 1, "CredentialCount must stay 1")

	fmt.Println("\n[附加现象] 登记声明不支持计数 (CounterCapable=false) 的认证器送来非零计数")
	soft, err := g.Register(guard.Registration{
		CredentialID:   "auth-soft-002",
		UserID:         "alice",
		RPID:           "login.example",
		Counter:        0,
		CounterCapable: false,
	})
	check(err == nil, "register counterless credential: %v", err)

	zeroVerdict, zeroErr := g.Authenticate(guard.Assertion{
		CredentialID: soft.CredentialID, UserID: "alice", RPID: "login.example", Counter: 0,
	})
	badVerdict, badErr := g.Authenticate(guard.Assertion{
		CredentialID: soft.CredentialID, UserID: "alice", RPID: "login.example", Counter: 1,
	})
	softRecord, ok := g.Lookup(soft.CredentialID)
	check(ok, "Lookup counterless failed")
	fmt.Printf("零计数断言   -> Accepted=%-5t error=%v Status=%s\n", zeroVerdict.Accepted, zeroErr, zeroVerdict.Status)
	fmt.Printf("非零计数断言 -> Accepted=%-5t error=%v Status=%s\n", badVerdict.Accepted, badErr, badVerdict.Status)
	fmt.Printf("事后记录     -> Status=%s Counter=%d Reason=%q（拒绝且不留状态变更，凭据仍可用）\n",
		softRecord.Status, softRecord.Counter, softRecord.QuarantineReason)
	check(errors.Is(badErr, guard.ErrCounterUnsupported), "expected ErrCounterUnsupported, got %v", badErr)
	check(softRecord.Status == guard.CredentialActive && softRecord.Counter == 0, "counterless state must remain untouched")

	fmt.Println("\n所有演示不变量校验通过。")
}
