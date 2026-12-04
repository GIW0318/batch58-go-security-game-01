package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-14"
)

var flowNow = time.Date(2026, 7, 10, 8, 45, 0, 0, time.UTC)

func newFlowTable() *impl.ConntrackFlowTable {
	t := impl.NewConntrackFlowTable(impl.FlowTableConfig{
		MaxFlows:    8,
		TCPIdle:     30 * time.Second,
		UDPIdle:     20 * time.Second,
		ClosingIdle: 5 * time.Second,
	})
	t.SetNow(flowNow)
	return t
}

func flowKey(proto, src string, srcPort int, dst string, dstPort int) impl.FlowKey {
	return impl.FlowKey{Proto: proto, SrcAddr: src, SrcPort: srcPort, DstAddr: dst, DstPort: dstPort}
}

func reverseFlowKey(k impl.FlowKey) impl.FlowKey {
	return impl.FlowKey{Proto: k.Proto, SrcAddr: k.DstAddr, SrcPort: k.DstPort, DstAddr: k.SrcAddr, DstPort: k.SrcPort}
}

func packetOf(k impl.FlowKey, flags uint8, bytes int64) impl.Packet {
	return impl.Packet{
		Proto:   k.Proto,
		SrcAddr: k.SrcAddr,
		SrcPort: k.SrcPort,
		DstAddr: k.DstAddr,
		DstPort: k.DstPort,
		Flags:   flags,
		Bytes:   bytes,
	}
}

func mustObserve(t *testing.T, table *impl.ConntrackFlowTable, pkt impl.Packet) impl.FlowDecision {
	t.Helper()
	decision, err := table.Observe(pkt)
	if err != nil {
		t.Fatalf("Observe(%+v) failed: %v", pkt, err)
	}
	return decision
}

func mustFlowRecord(t *testing.T, table *impl.ConntrackFlowTable, key impl.FlowKey) impl.FlowRecord {
	t.Helper()
	record, ok := table.Lookup(key)
	if !ok {
		t.Fatalf("Lookup(%+v) not found", key)
	}
	return record
}

func TestObserveRejectsInvalidPacket(t *testing.T) {
	table := newFlowTable()
	badProto := packetOf(flowKey("icmp", "10.0.0.1", 1000, "10.0.0.2", 80), 0, 10)
	if _, err := table.Observe(badProto); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("bad proto error = %v, want ErrInvalidPacket", err)
	}
	blankAddr := packetOf(flowKey("udp", "", 1000, "10.0.0.2", 80), 0, 10)
	if _, err := table.Observe(blankAddr); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("blank address error = %v, want ErrInvalidPacket", err)
	}
	zeroPort := packetOf(flowKey("udp", "10.0.0.1", 0, "10.0.0.2", 80), 0, 10)
	if _, err := table.Observe(zeroPort); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("zero port error = %v, want ErrInvalidPacket", err)
	}
	highPort := packetOf(flowKey("udp", "10.0.0.1", 1000, "10.0.0.2", 70000), 0, 10)
	if _, err := table.Observe(highPort); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("high port error = %v, want ErrInvalidPacket", err)
	}
	udpFlags := packetOf(flowKey("udp", "10.0.0.1", 1000, "10.0.0.2", 80), impl.FlagSYN, 10)
	if _, err := table.Observe(udpFlags); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("udp flags error = %v, want ErrInvalidPacket", err)
	}
	negativeBytes := packetOf(flowKey("udp", "10.0.0.1", 1000, "10.0.0.2", 80), 0, -1)
	if _, err := table.Observe(negativeBytes); !errors.Is(err, impl.ErrInvalidPacket) {
		t.Fatalf("negative bytes error = %v, want ErrInvalidPacket", err)
	}
}

func TestUDPFirstPacketCreatesFlow(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoUDP, "10.1.0.1", 41000, "10.1.0.2", 53)
	decision := mustObserve(t, table, packetOf(key, 0, 120))
	if !decision.Created || decision.State != impl.FlowEstablished {
		t.Fatalf("decision = %+v, want created established flow", decision)
	}
	if want := flowNow.Add(20 * time.Second); !decision.ExpiresAt.Equal(want) {
		t.Fatalf("decision expiry = %v, want %v", decision.ExpiresAt, want)
	}
	record := mustFlowRecord(t, table, key)
	if record.Packets != 1 || record.Bytes != 120 || record.State != impl.FlowEstablished {
		t.Fatalf("record = %+v, want one packet, 120 bytes, established", record)
	}
	if got := table.FlowCount(); got != 1 {
		t.Fatalf("flow count = %d, want 1", got)
	}
}

func TestTCPHandshakeCreatesAndEstablishes(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoTCP, "10.2.0.1", 50000, "10.2.0.2", 443)
	first := mustObserve(t, table, packetOf(key, impl.FlagSYN, 60))
	if !first.Created || first.State != impl.FlowNew {
		t.Fatalf("SYN decision = %+v, want created new flow", first)
	}
	second := mustObserve(t, table, packetOf(reverseFlowKey(key), impl.FlagSYN|impl.FlagACK, 60))
	if second.State != impl.FlowEstablished || second.Created {
		t.Fatalf("SYN-ACK decision = %+v, want established existing flow", second)
	}
	third := mustObserve(t, table, packetOf(reverseFlowKey(key), impl.FlagACK, 20))
	if third.State != impl.FlowEstablished {
		t.Fatalf("ACK decision = %+v, want established", third)
	}
	record := mustFlowRecord(t, table, key)
	if record.Packets != 3 || record.State != impl.FlowEstablished {
		t.Fatalf("record = %+v, want three packets established", record)
	}
	if got := table.FlowCount(); got != 1 {
		t.Fatalf("flow count = %d, want 1", got)
	}
}

func TestUnsolicitedACKRejected(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoTCP, "10.3.0.1", 50001, "10.3.0.2", 443)
	if _, err := table.Observe(packetOf(key, impl.FlagACK, 20)); !errors.Is(err, impl.ErrNoFlow) {
		t.Fatalf("unsolicited ACK error = %v, want ErrNoFlow", err)
	}
	if got := table.FlowCount(); got != 0 {
		t.Fatalf("flow count after rejected ACK = %d, want 0", got)
	}
}

func TestLookupMatchesBothDirections(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoUDP, "10.4.0.1", 42000, "10.4.0.2", 123)
	mustObserve(t, table, packetOf(key, 0, 64))
	record, ok := table.Lookup(reverseFlowKey(key))
	if !ok {
		t.Fatal("reverse lookup not found")
	}
	if record.State != impl.FlowEstablished || record.Key.Proto != impl.ProtoUDP {
		t.Fatalf("reverse record = %+v, want established udp flow", record)
	}
}

func TestFINMovesFlowToClosing(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoTCP, "10.5.0.1", 50002, "10.5.0.2", 443)
	mustObserve(t, table, packetOf(key, impl.FlagSYN, 60))
	mustObserve(t, table, packetOf(reverseFlowKey(key), impl.FlagACK, 20))
	decision := mustObserve(t, table, packetOf(key, impl.FlagFIN, 20))
	if decision.State != impl.FlowClosing {
		t.Fatalf("FIN decision state = %q, want closing", decision.State)
	}
	if want := flowNow.Add(5 * time.Second); !decision.ExpiresAt.Equal(want) {
		t.Fatalf("closing expiry = %v, want %v", decision.ExpiresAt, want)
	}
	table.SetNow(flowNow.Add(5 * time.Second))
	if got := table.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := table.FlowCount(); got != 0 {
		t.Fatalf("flow count after closing expiry = %d, want 0", got)
	}
}

func TestRSTClosesFlowImmediately(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoTCP, "10.6.0.1", 50003, "10.6.0.2", 443)
	mustObserve(t, table, packetOf(key, impl.FlagSYN, 60))
	decision := mustObserve(t, table, packetOf(key, impl.FlagRST, 20))
	if !decision.Closed || decision.State != impl.FlowClosed {
		t.Fatalf("RST decision = %+v, want closed verdict", decision)
	}
	if _, ok := table.Lookup(key); ok {
		t.Fatal("flow still present after RST")
	}
	if got := table.FlowCount(); got != 0 {
		t.Fatalf("flow count after RST = %d, want 0", got)
	}
}

func TestUDPIdleExpirySweep(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoUDP, "10.7.0.1", 43000, "10.7.0.2", 53)
	mustObserve(t, table, packetOf(key, 0, 80))
	table.SetNow(flowNow.Add(20 * time.Second))
	if got := table.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	if got := table.FlowCount(); got != 0 {
		t.Fatalf("flow count after sweep = %d, want 0", got)
	}
	if stats := table.Stats(); stats.Expired != 1 {
		t.Fatalf("expired counter = %d, want 1", stats.Expired)
	}
}

func TestTCPIdleRefreshExtendsExpiry(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoTCP, "10.8.0.1", 50004, "10.8.0.2", 443)
	mustObserve(t, table, packetOf(key, impl.FlagSYN, 60))
	table.SetNow(flowNow.Add(10 * time.Second))
	decision := mustObserve(t, table, packetOf(key, impl.FlagACK, 20))
	if decision.State != impl.FlowEstablished {
		t.Fatalf("ACK decision state = %q, want established", decision.State)
	}
	if want := flowNow.Add(40 * time.Second); !decision.ExpiresAt.Equal(want) {
		t.Fatalf("refreshed expiry = %v, want %v", decision.ExpiresAt, want)
	}
	table.SetNow(flowNow.Add(35 * time.Second))
	if got := table.SweepExpired(); got != 0 {
		t.Fatalf("SweepExpired before refreshed expiry = %d, want 0", got)
	}
	table.SetNow(flowNow.Add(41 * time.Second))
	if got := table.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired after refreshed expiry = %d, want 1", got)
	}
}

func TestDuplicateSYNKeepsSingleFlow(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoTCP, "10.9.0.1", 50005, "10.9.0.2", 443)
	mustObserve(t, table, packetOf(key, impl.FlagSYN, 60))
	table.SetNow(flowNow.Add(7 * time.Second))
	decision := mustObserve(t, table, packetOf(key, impl.FlagSYN, 60))
	if decision.Created || decision.State != impl.FlowNew {
		t.Fatalf("duplicate SYN decision = %+v, want existing new flow", decision)
	}
	if got := table.FlowCount(); got != 1 {
		t.Fatalf("flow count after duplicate SYN = %d, want 1", got)
	}
	if want := flowNow.Add(37 * time.Second); !decision.ExpiresAt.Equal(want) {
		t.Fatalf("refreshed expiry = %v, want %v", decision.ExpiresAt, want)
	}
}

func TestMaxFlowsEvictsLeastRecentlySeen(t *testing.T) {
	table := impl.NewConntrackFlowTable(impl.FlowTableConfig{
		MaxFlows:    3,
		TCPIdle:     30 * time.Second,
		UDPIdle:     20 * time.Second,
		ClosingIdle: 5 * time.Second,
	})
	table.SetNow(flowNow)
	keyA := flowKey(impl.ProtoUDP, "10.10.0.1", 44001, "10.10.0.2", 53)
	keyB := flowKey(impl.ProtoUDP, "10.10.0.3", 44002, "10.10.0.2", 53)
	keyC := flowKey(impl.ProtoUDP, "10.10.0.5", 44003, "10.10.0.2", 53)
	keyD := flowKey(impl.ProtoUDP, "10.10.0.7", 44004, "10.10.0.2", 53)
	mustObserve(t, table, packetOf(keyA, 0, 10))
	table.SetNow(flowNow.Add(1 * time.Second))
	mustObserve(t, table, packetOf(keyB, 0, 10))
	table.SetNow(flowNow.Add(2 * time.Second))
	mustObserve(t, table, packetOf(keyC, 0, 10))
	table.SetNow(flowNow.Add(3 * time.Second))
	mustObserve(t, table, packetOf(keyB, 0, 10))
	table.SetNow(flowNow.Add(4 * time.Second))
	decision := mustObserve(t, table, packetOf(keyD, 0, 10))
	if !decision.Evicted {
		t.Fatalf("decision = %+v, want eviction flag", decision)
	}
	if _, ok := table.Lookup(keyA); ok {
		t.Fatal("least recently seen flow A still present")
	}
	for _, key := range []impl.FlowKey{keyB, keyC, keyD} {
		if _, ok := table.Lookup(key); !ok {
			t.Fatalf("flow %+v missing after eviction", key)
		}
	}
	if got := table.FlowCount(); got != 3 {
		t.Fatalf("flow count after eviction = %d, want 3", got)
	}
	if stats := table.Stats(); stats.Evicted != 1 {
		t.Fatalf("evicted counter = %d, want 1", stats.Evicted)
	}
}

func TestConcurrentObserveCreatesSingleFlow(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoTCP, "10.11.0.1", 50006, "10.11.0.2", 443)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := table.Observe(packetOf(key, impl.FlagSYN, 60))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Observe error = %v", err)
		}
	}
	if got := table.FlowCount(); got != 1 {
		t.Fatalf("flow count after concurrent observe = %d, want 1", got)
	}
	if stats := table.Stats(); stats.Created != 1 {
		t.Fatalf("created counter = %d, want 1", stats.Created)
	}
}

func TestCloseFlowRemovesBothDirections(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoUDP, "10.12.0.1", 45000, "10.12.0.2", 53)
	mustObserve(t, table, packetOf(key, 0, 10))
	if !table.CloseFlow(reverseFlowKey(key)) {
		t.Fatal("CloseFlow(reverse) = false, want true")
	}
	if got := table.FlowCount(); got != 0 {
		t.Fatalf("flow count after close = %d, want 0", got)
	}
	if table.CloseFlow(key) {
		t.Fatal("second CloseFlow = true, want false")
	}
}

func TestSnapshotRestorePreservesFlows(t *testing.T) {
	table := newFlowTable()
	udpKey := flowKey(impl.ProtoUDP, "10.13.0.1", 46000, "10.13.0.2", 53)
	tcpKey := flowKey(impl.ProtoTCP, "10.13.0.3", 50007, "10.13.0.4", 443)
	mustObserve(t, table, packetOf(udpKey, 0, 40))
	mustObserve(t, table, packetOf(tcpKey, impl.FlagSYN, 60))
	table.SetNow(flowNow.Add(2 * time.Second))
	mustObserve(t, table, packetOf(tcpKey, impl.FlagACK, 20))
	data, err := table.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFlowTable()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(flowNow.Add(2 * time.Second))
	if got := restored.FlowCount(); got != 2 {
		t.Fatalf("restored flow count = %d, want 2", got)
	}
	udpRecord := mustFlowRecord(t, restored, udpKey)
	tcpRecord := mustFlowRecord(t, restored, reverseFlowKey(tcpKey))
	if udpRecord.State != impl.FlowEstablished || tcpRecord.State != impl.FlowEstablished {
		t.Fatalf("restored states = %q/%q, want both established", udpRecord.State, tcpRecord.State)
	}
	if !udpRecord.ExpiresAt.Equal(flowNow.Add(20 * time.Second)) {
		t.Fatalf("restored udp expiry = %v, want %v", udpRecord.ExpiresAt, flowNow.Add(20*time.Second))
	}
	if !tcpRecord.ExpiresAt.Equal(flowNow.Add(32 * time.Second)) {
		t.Fatalf("restored tcp expiry = %v, want %v", tcpRecord.ExpiresAt, flowNow.Add(32*time.Second))
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	table := newFlowTable()
	key := flowKey(impl.ProtoUDP, "10.14.0.1", 47000, "10.14.0.2", 53)
	mustObserve(t, table, packetOf(key, 0, 10))
	if err := table.Restore([]byte("not-a-flow-table-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := table.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := table.FlowCount(); got != 1 {
		t.Fatalf("flow count after bad restore = %d, want 1", got)
	}
	if _, ok := table.Lookup(key); !ok {
		t.Fatal("flow missing after bad restore")
	}
}
