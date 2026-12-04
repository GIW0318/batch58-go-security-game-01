package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-01"
)

var flowNow = time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)

func newFlowWarden() *impl.FlowStateWarden {
	w := impl.NewFlowStateWarden(impl.FlowConfig{
		MaxEntries:     8,
		MaxPerSource:   4,
		NewFlowTTL:     30 * time.Second,
		EstablishedTTL: 5 * time.Minute,
		ClosingTTL:     30 * time.Second,
	})
	w.SetNow(flowNow)
	return w
}

func flowKey(source, dest string, sourcePort, destPort int, protocol string) impl.FlowKey {
	return impl.FlowKey{
		SourceAddr: source,
		DestAddr:   dest,
		SourcePort: sourcePort,
		DestPort:   destPort,
		Protocol:   protocol,
	}
}

func defaultKey() impl.FlowKey {
	return flowKey("10.0.0.1", "10.0.0.2", 40000, 443, "tcp")
}

func packet(key impl.FlowKey, direction, flags string) impl.FlowPacket {
	return impl.FlowPacket{Key: key, Direction: direction, TCPFlags: flags}
}

func mustAdmit(t *testing.T, w *impl.FlowStateWarden, p impl.FlowPacket) impl.FlowVerdict {
	t.Helper()
	verdict, err := w.Admit(p)
	if err != nil {
		t.Fatalf("Admit(%s/%s) failed: %v", p.Direction, p.TCPFlags, err)
	}
	return verdict
}

func mustEstablish(t *testing.T, w *impl.FlowStateWarden, key impl.FlowKey) {
	t.Helper()
	if v := mustAdmit(t, w, packet(key, "out", "SYN")); !v.Allowed || v.State != impl.FlowNew {
		t.Fatalf("SYN verdict = %+v, want allowed new", v)
	}
	if v := mustAdmit(t, w, packet(key, "in", "SYN-ACK")); !v.Allowed || v.State != impl.FlowEstablished {
		t.Fatalf("SYN-ACK verdict = %+v, want allowed established", v)
	}
}

func TestOutboundSYNCreatesNewEntry(t *testing.T) {
	w := newFlowWarden()
	key := defaultKey()
	verdict := mustAdmit(t, w, packet(key, "out", "SYN"))
	if !verdict.Allowed || verdict.State != impl.FlowNew || verdict.Reason != "" {
		t.Fatalf("verdict = %+v, want allowed new", verdict)
	}
	if !verdict.Entry.ExpiresAt.Equal(flowNow.Add(30 * time.Second)) {
		t.Fatalf("new expiry = %v, want %v", verdict.Entry.ExpiresAt, flowNow.Add(30*time.Second))
	}
	if got := w.FlowCount(); got != 1 {
		t.Fatalf("flow count = %d, want 1", got)
	}
	if got := w.CountBySource("10.0.0.1"); got != 1 {
		t.Fatalf("source count = %d, want 1", got)
	}
	entry, ok := w.Lookup(key)
	if !ok || entry.State != impl.FlowNew || entry.Packets != 1 {
		t.Fatalf("lookup = %+v/%v, want new with one packet", entry, ok)
	}
}

func TestInboundSYNACKEstablishesFlow(t *testing.T) {
	w := newFlowWarden()
	key := defaultKey()
	mustAdmit(t, w, packet(key, "out", "SYN"))
	verdict := mustAdmit(t, w, packet(key, "in", "SYN-ACK"))
	if !verdict.Allowed || verdict.State != impl.FlowEstablished {
		t.Fatalf("SYN-ACK verdict = %+v, want allowed established", verdict)
	}
	if !verdict.Entry.ExpiresAt.Equal(flowNow.Add(5 * time.Minute)) {
		t.Fatalf("established expiry = %v, want %v", verdict.Entry.ExpiresAt, flowNow.Add(5*time.Minute))
	}
	entry, ok := w.Lookup(key)
	if !ok || entry.State != impl.FlowEstablished || entry.Packets != 2 {
		t.Fatalf("lookup = %+v/%v, want established with two packets", entry, ok)
	}
}

func TestUnsolicitedInboundDenied(t *testing.T) {
	w := newFlowWarden()
	verdict := mustAdmit(t, w, packet(defaultKey(), "in", "SYN-ACK"))
	if verdict.Allowed || verdict.Reason != "unsolicited" {
		t.Fatalf("verdict = %+v, want denied as unsolicited", verdict)
	}
	if got := w.FlowCount(); got != 0 {
		t.Fatalf("flow count = %d, want 0", got)
	}
	if stats := w.Stats(); stats.Denied != 1 {
		t.Fatalf("denied count = %d, want 1", stats.Denied)
	}
}

func TestInvalidPacketRejected(t *testing.T) {
	w := newFlowWarden()
	cases := []impl.FlowPacket{
		packet(flowKey(" ", "10.0.0.2", 40000, 443, "tcp"), "out", "SYN"),
		packet(flowKey("10.0.0.1", "10.0.0.2", 40000, 443, "icmp"), "out", "SYN"),
		packet(flowKey("10.0.0.1", "10.0.0.2", 0, 443, "tcp"), "out", "SYN"),
		packet(defaultKey(), "sideways", "SYN"),
		packet(defaultKey(), "out", ""),
		packet(flowKey("10.0.0.1", "10.0.0.2", 5353, 53, "udp"), "out", "SYN"),
	}
	for i, p := range cases {
		if _, err := w.Admit(p); !errors.Is(err, impl.ErrInvalidFlow) {
			t.Fatalf("case %d error = %v, want ErrInvalidFlow", i, err)
		}
	}
	if got := w.FlowCount(); got != 0 {
		t.Fatalf("flow count after invalid packets = %d, want 0", got)
	}
}

func TestNonSYNNewOutboundDenied(t *testing.T) {
	w := newFlowWarden()
	verdict := mustAdmit(t, w, packet(defaultKey(), "out", "ACK"))
	if verdict.Allowed || verdict.Reason != "invalid-new-flow" {
		t.Fatalf("verdict = %+v, want denied as invalid new flow", verdict)
	}
	if got := w.FlowCount(); got != 0 {
		t.Fatalf("flow count = %d, want 0", got)
	}
}

func TestEstablishedIdleExpiry(t *testing.T) {
	w := newFlowWarden()
	key := defaultKey()
	mustEstablish(t, w, key)
	firstDeadline := flowNow.Add(5 * time.Minute)
	w.SetNow(firstDeadline.Add(-time.Nanosecond))
	verdict := mustAdmit(t, w, packet(key, "in", "ACK"))
	if !verdict.Allowed || verdict.State != impl.FlowEstablished {
		t.Fatalf("ACK before deadline = %+v, want allowed established", verdict)
	}
	secondDeadline := verdict.Entry.ExpiresAt
	if !secondDeadline.Equal(firstDeadline.Add(-time.Nanosecond).Add(5 * time.Minute)) {
		t.Fatalf("refreshed deadline = %v, want one established TTL after activity", secondDeadline)
	}
	w.SetNow(secondDeadline)
	verdict = mustAdmit(t, w, packet(key, "in", "ACK"))
	if verdict.Allowed || verdict.Reason != "unsolicited" {
		t.Fatalf("ACK at deadline = %+v, want denied", verdict)
	}
	if _, ok := w.Lookup(key); ok {
		t.Fatal("expired flow still present in lookup")
	}
}

func TestClosingStateExpiry(t *testing.T) {
	w := newFlowWarden()
	key := defaultKey()
	mustEstablish(t, w, key)
	verdict := mustAdmit(t, w, packet(key, "out", "FIN"))
	if !verdict.Allowed || verdict.State != impl.FlowClosing {
		t.Fatalf("FIN verdict = %+v, want allowed closing", verdict)
	}
	deadline := flowNow.Add(30 * time.Second)
	if !verdict.Entry.ExpiresAt.Equal(deadline) {
		t.Fatalf("closing deadline = %v, want %v", verdict.Entry.ExpiresAt, deadline)
	}
	w.SetNow(deadline.Add(-time.Nanosecond))
	if v := mustAdmit(t, w, packet(key, "in", "ACK")); !v.Allowed || v.State != impl.FlowClosing {
		t.Fatalf("ACK before closing deadline = %+v, want allowed closing", v)
	}
	w.SetNow(deadline)
	if v := mustAdmit(t, w, packet(key, "in", "ACK")); v.Allowed {
		t.Fatalf("ACK at closing deadline = %+v, want denied", v)
	}
	second := flowKey("10.0.0.1", "10.0.0.3", 40001, 443, "tcp")
	if err := w.Close(second); !errors.Is(err, impl.ErrFlowNotFound) {
		t.Fatalf("close unknown error = %v, want ErrFlowNotFound", err)
	}
	mustAdmit(t, w, packet(second, "out", "SYN"))
	if err := w.Close(second); err != nil {
		t.Fatalf("Close(second) failed: %v", err)
	}
	entry, ok := w.Lookup(second)
	if !ok || entry.State != impl.FlowClosing {
		t.Fatalf("second entry = %+v/%v, want closing", entry, ok)
	}
}

func TestRSTClosesFlow(t *testing.T) {
	w := newFlowWarden()
	key := defaultKey()
	mustEstablish(t, w, key)
	verdict := mustAdmit(t, w, packet(key, "in", "RST"))
	if !verdict.Allowed || verdict.State != impl.FlowClosing {
		t.Fatalf("RST verdict = %+v, want allowed closing", verdict)
	}
	entry, ok := w.Lookup(key)
	if !ok || entry.State != impl.FlowClosing {
		t.Fatalf("lookup after RST = %+v/%v, want closing", entry, ok)
	}
	if v := mustAdmit(t, w, packet(key, "out", "ACK")); !v.Allowed || v.State != impl.FlowClosing {
		t.Fatalf("outbound ACK after RST = %+v, want allowed closing", v)
	}
}

func TestPerSourceBudget(t *testing.T) {
	w := impl.NewFlowStateWarden(impl.FlowConfig{
		MaxEntries:     10,
		MaxPerSource:   2,
		NewFlowTTL:     30 * time.Second,
		EstablishedTTL: 5 * time.Minute,
		ClosingTTL:     30 * time.Second,
	})
	w.SetNow(flowNow)
	first := flowKey("10.0.0.1", "10.0.0.2", 40001, 443, "tcp")
	second := flowKey("10.0.0.1", "10.0.0.3", 40002, 443, "tcp")
	third := flowKey("10.0.0.1", "10.0.0.4", 40003, 443, "tcp")
	other := flowKey("10.0.0.9", "10.0.0.2", 40004, 443, "tcp")
	mustAdmit(t, w, packet(first, "out", "SYN"))
	mustAdmit(t, w, packet(second, "out", "SYN"))
	verdict := mustAdmit(t, w, packet(third, "out", "SYN"))
	if verdict.Allowed || verdict.Reason != "source_budget" {
		t.Fatalf("third flow verdict = %+v, want denied by source budget", verdict)
	}
	if got := w.CountBySource("10.0.0.1"); got != 2 {
		t.Fatalf("source count = %d, want 2", got)
	}
	if v := mustAdmit(t, w, packet(other, "out", "SYN")); !v.Allowed {
		t.Fatalf("other source verdict = %+v, want allowed", v)
	}
}

func TestGlobalTableBudget(t *testing.T) {
	w := impl.NewFlowStateWarden(impl.FlowConfig{
		MaxEntries:     2,
		MaxPerSource:   10,
		NewFlowTTL:     30 * time.Second,
		EstablishedTTL: 5 * time.Minute,
		ClosingTTL:     30 * time.Second,
	})
	w.SetNow(flowNow)
	first := flowKey("10.0.0.1", "10.0.0.2", 40001, 443, "tcp")
	second := flowKey("10.0.0.2", "10.0.0.3", 40002, 443, "tcp")
	third := flowKey("10.0.0.3", "10.0.0.4", 40003, 443, "tcp")
	mustAdmit(t, w, packet(first, "out", "SYN"))
	mustAdmit(t, w, packet(second, "out", "SYN"))
	verdict := mustAdmit(t, w, packet(third, "out", "SYN"))
	if verdict.Allowed || verdict.Reason != "table_budget" {
		t.Fatalf("third flow verdict = %+v, want denied by table budget", verdict)
	}
	if got := w.FlowCount(); got != 2 {
		t.Fatalf("flow count = %d, want 2", got)
	}
	if _, ok := w.Lookup(first); !ok {
		t.Fatal("existing flow was evicted when the table budget was hit")
	}
}

func TestUDPFlowLifecycle(t *testing.T) {
	w := newFlowWarden()
	key := flowKey("10.0.0.1", "10.0.0.2", 5353, 53, "udp")
	verdict := mustAdmit(t, w, packet(key, "out", ""))
	if !verdict.Allowed || verdict.State != impl.FlowNew {
		t.Fatalf("UDP first packet = %+v, want allowed new", verdict)
	}
	if !verdict.Entry.ExpiresAt.Equal(flowNow.Add(30 * time.Second)) {
		t.Fatalf("UDP new deadline = %v, want %v", verdict.Entry.ExpiresAt, flowNow.Add(30*time.Second))
	}
	verdict = mustAdmit(t, w, packet(key, "in", ""))
	if !verdict.Allowed || verdict.State != impl.FlowEstablished {
		t.Fatalf("UDP reply = %+v, want allowed established", verdict)
	}
	if !verdict.Entry.ExpiresAt.Equal(flowNow.Add(5 * time.Minute)) {
		t.Fatalf("UDP established deadline = %v, want %v", verdict.Entry.ExpiresAt, flowNow.Add(5*time.Minute))
	}
	w.SetNow(flowNow.Add(5 * time.Minute))
	if v := mustAdmit(t, w, packet(key, "in", "")); v.Allowed {
		t.Fatalf("UDP at deadline = %+v, want denied", v)
	}
}

func TestDuplicateSYNIsIdempotent(t *testing.T) {
	w := newFlowWarden()
	key := defaultKey()
	first := mustAdmit(t, w, packet(key, "out", "SYN"))
	w.SetNow(flowNow.Add(10 * time.Second))
	second := mustAdmit(t, w, packet(key, "out", "SYN"))
	if !second.Allowed || second.State != impl.FlowNew {
		t.Fatalf("retransmitted SYN = %+v, want allowed new", second)
	}
	if !second.Entry.ExpiresAt.Equal(first.Entry.ExpiresAt) {
		t.Fatalf("retransmitted SYN moved deadline from %v to %v", first.Entry.ExpiresAt, second.Entry.ExpiresAt)
	}
	if second.Entry.Packets != 2 {
		t.Fatalf("packet count = %d, want 2", second.Entry.Packets)
	}
	if got := w.FlowCount(); got != 1 {
		t.Fatalf("flow count = %d, want 1", got)
	}
}

func TestConcurrentFirstPacketSingleEntry(t *testing.T) {
	w := newFlowWarden()
	key := defaultKey()
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := w.Admit(packet(key, "out", "SYN"))
			if err == nil && !verdict.Allowed {
				err = errors.New("concurrent first packet denied")
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent admit error = %v", err)
		}
	}
	if got := w.FlowCount(); got != 1 {
		t.Fatalf("flow count = %d, want 1", got)
	}
	entry, ok := w.Lookup(key)
	if !ok || entry.Packets != workers {
		t.Fatalf("entry = %+v/%v, want %d packets", entry, ok, workers)
	}
}

func TestSnapshotRestorePreservesFlows(t *testing.T) {
	w := newFlowWarden()
	key := defaultKey()
	mustEstablish(t, w, key)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFlowWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(flowNow)
	entry, ok := restored.Lookup(key)
	if !ok || entry.State != impl.FlowEstablished {
		t.Fatalf("restored entry = %+v/%v, want established", entry, ok)
	}
	if !entry.ExpiresAt.Equal(flowNow.Add(5 * time.Minute)) {
		t.Fatalf("restored deadline = %v, want %v", entry.ExpiresAt, flowNow.Add(5*time.Minute))
	}
	restored.SetNow(flowNow.Add(5 * time.Minute))
	if v := mustAdmit(t, restored, packet(key, "in", "ACK")); v.Allowed {
		t.Fatalf("restored flow at deadline = %+v, want denied", v)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestSweepExpiredAndStats(t *testing.T) {
	w := newFlowWarden()
	first := flowKey("10.0.0.1", "10.0.0.2", 5353, 53, "udp")
	second := flowKey("10.0.0.1", "10.0.0.3", 5354, 53, "udp")
	mustAdmit(t, w, packet(first, "out", ""))
	mustAdmit(t, w, packet(second, "out", ""))
	w.SetNow(flowNow.Add(30 * time.Second))
	if got := w.SweepExpired(); got != 2 {
		t.Fatalf("SweepExpired = %d, want 2", got)
	}
	if got := w.SweepExpired(); got != 0 {
		t.Fatalf("second SweepExpired = %d, want 0", got)
	}
	if got := w.FlowCount(); got != 0 {
		t.Fatalf("flow count after sweep = %d, want 0", got)
	}
	stats := w.Stats()
	if stats.Active != 0 || stats.Admitted != 2 || stats.Denied != 0 {
		t.Fatalf("stats after sweep = %+v, want 0 active, 2 admitted", stats)
	}
	if v := mustAdmit(t, w, packet(defaultKey(), "in", "SYN-ACK")); v.Allowed {
		t.Fatalf("inbound after sweep = %+v, want denied", v)
	}
	if stats := w.Stats(); stats.Denied != 1 {
		t.Fatalf("denied count = %d, want 1", stats.Denied)
	}
}
