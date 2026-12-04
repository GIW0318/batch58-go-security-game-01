package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch58-go-game-dev-15"
)

func newAuctionLedger() *impl.AuctionEscrowLedger {
	return impl.NewAuctionEscrowLedger(impl.AuctionConfig{
		MaxHoldPerBidder:      1000,
		MaxOpenPerSeller:      5,
		ExtensionWindowFrames: 0,
		ExtensionFrames:       10,
		MaxExtensions:         0,
	})
}

func listAuction(t *testing.T, l *impl.AuctionEscrowLedger, id, seller, item string, start, increment, duration int64) impl.AuctionView {
	t.Helper()
	view, err := l.List(impl.ListingRequest{
		AuctionID:      id,
		SellerID:       seller,
		ItemID:         item,
		StartBid:       start,
		MinIncrement:   increment,
		DurationFrames: duration,
	})
	if err != nil {
		t.Fatalf("List(%q) failed: %v", id, err)
	}
	return view
}

func mustBid(t *testing.T, l *impl.AuctionEscrowLedger, auctionID, bidder string, amount int64, requestID string) impl.BidReceipt {
	t.Helper()
	receipt, err := l.Bid(auctionID, bidder, amount, requestID)
	if err != nil {
		t.Fatalf("Bid(%q, %q, %d) failed: %v", auctionID, bidder, amount, err)
	}
	return receipt
}

func mustAuctionView(t *testing.T, l *impl.AuctionEscrowLedger, auctionID string) impl.AuctionView {
	t.Helper()
	view, ok := l.Lookup(auctionID)
	if !ok {
		t.Fatalf("Lookup(%q) not found", auctionID)
	}
	return view
}

func TestListRejectsInvalidListing(t *testing.T) {
	l := newAuctionLedger()
	bad := []impl.ListingRequest{
		{AuctionID: "", SellerID: "seller-1", ItemID: "item-1", StartBid: 100, MinIncrement: 10, DurationFrames: 100},
		{AuctionID: "a-1", SellerID: "", ItemID: "item-1", StartBid: 100, MinIncrement: 10, DurationFrames: 100},
		{AuctionID: "a-1", SellerID: "seller-1", ItemID: "", StartBid: 100, MinIncrement: 10, DurationFrames: 100},
		{AuctionID: "a-1", SellerID: "seller-1", ItemID: "item-1", StartBid: 0, MinIncrement: 10, DurationFrames: 100},
		{AuctionID: "a-1", SellerID: "seller-1", ItemID: "item-1", StartBid: 100, MinIncrement: 0, DurationFrames: 100},
		{AuctionID: "a-1", SellerID: "seller-1", ItemID: "item-1", StartBid: 100, MinIncrement: 10, DurationFrames: 0},
	}
	for i, req := range bad {
		if _, err := l.List(req); !errors.Is(err, impl.ErrInvalidListing) {
			t.Fatalf("invalid listing %d error = %v, want ErrInvalidListing", i, err)
		}
	}
	listAuction(t, l, "a-1", "seller-1", "item-1", 100, 10, 100)
	if _, err := l.List(impl.ListingRequest{AuctionID: "a-1", SellerID: "seller-1", ItemID: "item-2", StartBid: 100, MinIncrement: 10, DurationFrames: 100}); !errors.Is(err, impl.ErrAuctionExists) {
		t.Fatalf("duplicate auction error = %v, want ErrAuctionExists", err)
	}
	budgeted := impl.NewAuctionEscrowLedger(impl.AuctionConfig{
		MaxHoldPerBidder: 1000,
		MaxOpenPerSeller: 2,
		MaxExtensions:    0,
	})
	listAuction(t, budgeted, "b-1", "seller-2", "item-1", 100, 10, 100)
	listAuction(t, budgeted, "b-2", "seller-2", "item-2", 100, 10, 100)
	if _, err := budgeted.List(impl.ListingRequest{AuctionID: "b-3", SellerID: "seller-2", ItemID: "item-3", StartBid: 100, MinIncrement: 10, DurationFrames: 100}); !errors.Is(err, impl.ErrSellerBudget) {
		t.Fatalf("seller budget error = %v, want ErrSellerBudget", err)
	}
}

func TestListCreatesOpenAuction(t *testing.T) {
	l := newAuctionLedger()
	view := listAuction(t, l, "a-2", "seller-3", "item-3", 100, 25, 100)
	if view.Status != impl.AuctionOpen || view.CloseFrame != 100 || view.OpenedFrame != 0 {
		t.Fatalf("listed view = %+v, want open closing at frame 100", view)
	}
	if view.StartBid != 100 || view.MinIncrement != 25 || view.HighestBid != 0 {
		t.Fatalf("listed terms = %+v, want start 100 increment 25 no bids", view)
	}
	if got := l.OpenCount(); got != 1 {
		t.Fatalf("open count = %d, want 1", got)
	}
	if got := mustAuctionView(t, l, "a-2"); got.Status != impl.AuctionOpen {
		t.Fatalf("lookup status = %q, want open", got.Status)
	}
}

func TestBidBelowStartRejected(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-3", "seller-4", "item-4", 100, 10, 100)
	if _, err := l.Bid("a-3", "bidder-1", 99, "request-1"); !errors.Is(err, impl.ErrBidTooLow) {
		t.Fatalf("below start error = %v, want ErrBidTooLow", err)
	}
	if got := l.Held("bidder-1"); got != 0 {
		t.Fatalf("hold after rejected bid = %d, want 0", got)
	}
}

func TestFirstBidHoldsAmount(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-4", "seller-5", "item-5", 100, 10, 100)
	receipt := mustBid(t, l, "a-4", "bidder-2", 100, "request-1")
	if receipt.Amount != 100 || receipt.Hold != 100 || receipt.Frame != 0 || receipt.CloseFrame != 100 || receipt.Replay {
		t.Fatalf("receipt = %+v, want amount/hold 100 at frame 0 closing 100", receipt)
	}
	if got := l.Held("bidder-2"); got != 100 {
		t.Fatalf("hold = %d, want 100", got)
	}
	view := mustAuctionView(t, l, "a-4")
	if view.HighestBid != 100 || view.HighestBidder != "bidder-2" {
		t.Fatalf("auction view = %+v, want highest 100 by bidder-2", view)
	}
	again, err := l.Bid("a-4", "bidder-2", 100, "request-1")
	if err != nil {
		t.Fatalf("replayed bid failed: %v", err)
	}
	if !again.Replay || again.Amount != 100 || again.Hold != 100 {
		t.Fatalf("replayed receipt = %+v, want replay of 100 hold", again)
	}
	if got := l.Held("bidder-2"); got != 100 {
		t.Fatalf("hold after replay = %d, want 100", got)
	}
}

func TestBidBelowIncrementRejected(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-5", "seller-6", "item-6", 100, 50, 100)
	mustBid(t, l, "a-5", "bidder-3", 100, "request-1")
	if _, err := l.Bid("a-5", "bidder-4", 149, "request-2"); !errors.Is(err, impl.ErrBidTooLow) {
		t.Fatalf("below increment error = %v, want ErrBidTooLow", err)
	}
	receipt := mustBid(t, l, "a-5", "bidder-4", 150, "request-2")
	if receipt.Hold != 150 {
		t.Fatalf("second bid hold = %d, want 150", receipt.Hold)
	}
}

func TestOutbidReleasesPreviousHold(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-6", "seller-7", "item-7", 100, 10, 100)
	mustBid(t, l, "a-6", "bidder-5", 100, "request-1")
	mustBid(t, l, "a-6", "bidder-6", 150, "request-2")
	if got := l.Held("bidder-5"); got != 0 {
		t.Fatalf("previous bidder hold = %d, want 0", got)
	}
	if got := l.Held("bidder-6"); got != 150 {
		t.Fatalf("new bidder hold = %d, want 150", got)
	}
	view := mustAuctionView(t, l, "a-6")
	if view.HighestBidder != "bidder-6" || view.HighestBid != 150 {
		t.Fatalf("auction view = %+v, want highest 150 by bidder-6", view)
	}
}

func TestSelfRaiseReplacesHold(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-7", "seller-8", "item-8", 100, 10, 100)
	mustBid(t, l, "a-7", "bidder-7", 100, "request-1")
	receipt := mustBid(t, l, "a-7", "bidder-7", 150, "request-2")
	if receipt.Hold != 150 {
		t.Fatalf("self raise hold = %d, want 150", receipt.Hold)
	}
	if got := l.Held("bidder-7"); got != 150 {
		t.Fatalf("bidder hold after self raise = %d, want 150, not accumulated", got)
	}
}

func TestHoldBudgetRejects(t *testing.T) {
	l := impl.NewAuctionEscrowLedger(impl.AuctionConfig{
		MaxHoldPerBidder: 150,
		MaxOpenPerSeller: 3,
		MaxExtensions:    0,
	})
	listAuction(t, l, "a-8", "seller-9", "item-9", 100, 10, 100)
	if _, err := l.Bid("a-8", "bidder-8", 200, "request-1"); !errors.Is(err, impl.ErrHoldBudget) {
		t.Fatalf("over budget error = %v, want ErrHoldBudget", err)
	}
	if got := l.Held("bidder-8"); got != 0 {
		t.Fatalf("hold after rejected bid = %d, want 0", got)
	}
	mustBid(t, l, "a-8", "bidder-8", 150, "request-2")
	if got := l.Held("bidder-8"); got != 150 {
		t.Fatalf("hold at budget = %d, want 150", got)
	}
}

func TestSellerCannotBid(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-9", "seller-10", "item-10", 100, 10, 100)
	if _, err := l.Bid("a-9", "seller-10", 100, "request-1"); !errors.Is(err, impl.ErrSellerBid) {
		t.Fatalf("seller bid error = %v, want ErrSellerBid", err)
	}
	if got := l.Held("seller-10"); got != 0 {
		t.Fatalf("seller hold = %d, want 0", got)
	}
}

func TestBidAtCloseRejected(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-10", "seller-11", "item-11", 100, 10, 100)
	if err := l.AdvanceTo(100); err != nil {
		t.Fatalf("AdvanceTo(100) failed: %v", err)
	}
	if _, err := l.Bid("a-10", "bidder-9", 100, "request-1"); !errors.Is(err, impl.ErrAuctionClosed) {
		t.Fatalf("bid at close error = %v, want ErrAuctionClosed", err)
	}
}

func TestAntiSnipingExtendsClose(t *testing.T) {
	l := impl.NewAuctionEscrowLedger(impl.AuctionConfig{
		MaxHoldPerBidder:      1000,
		MaxOpenPerSeller:      3,
		ExtensionWindowFrames: 10,
		ExtensionFrames:       50,
		MaxExtensions:         2,
	})
	listAuction(t, l, "a-11", "seller-12", "item-12", 100, 10, 100)
	if err := l.AdvanceTo(95); err != nil {
		t.Fatalf("AdvanceTo(95) failed: %v", err)
	}
	receipt := mustBid(t, l, "a-11", "bidder-10", 100, "request-1")
	if receipt.CloseFrame != 150 {
		t.Fatalf("extended close = %d, want 150", receipt.CloseFrame)
	}
	view := mustAuctionView(t, l, "a-11")
	if view.CloseFrame != 150 || view.Extensions != 1 {
		t.Fatalf("auction after extension = %+v, want close 150 extensions 1", view)
	}
}

func TestConcurrentBidsSingleWinner(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-12", "seller-13", "item-13", 100, 10, 100)
	const workers = 32
	type outcome struct {
		receipt impl.BidReceipt
		err     error
	}
	var wg sync.WaitGroup
	results := make(chan outcome, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			receipt, err := l.Bid("a-12", fmt.Sprintf("bidder-%02d", n), 100, fmt.Sprintf("request-%02d", n))
			results <- outcome{receipt: receipt, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	success := 0
	tooLow := 0
	winner := ""
	for result := range results {
		switch {
		case result.err == nil:
			success++
			winner = result.receipt.BidderID
		case errors.Is(result.err, impl.ErrBidTooLow):
			tooLow++
		default:
			t.Fatalf("concurrent bid error = %v, want nil or ErrBidTooLow", result.err)
		}
	}
	if success != 1 || tooLow != workers-1 {
		t.Fatalf("concurrent outcomes = %d success / %d too low, want 1 / %d", success, tooLow, workers-1)
	}
	if got := l.Held(winner); got != 100 {
		t.Fatalf("winner hold = %d, want 100", got)
	}
	view := mustAuctionView(t, l, "a-12")
	if view.HighestBidder != winner || view.HighestBid != 100 {
		t.Fatalf("auction view = %+v, want highest 100 by %q", view, winner)
	}
}

func TestSettleCapturesHoldAndIsIdempotent(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-13", "seller-14", "item-14", 100, 10, 100)
	mustBid(t, l, "a-13", "bidder-11", 100, "request-1")
	if err := l.AdvanceTo(100); err != nil {
		t.Fatalf("AdvanceTo(100) failed: %v", err)
	}
	result, err := l.Settle("a-13")
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if !result.Settled || result.Status != impl.AuctionSettled || result.WinnerID != "bidder-11" || result.Amount != 100 {
		t.Fatalf("settle result = %+v, want settled 100 by bidder-11", result)
	}
	if got := l.Held("bidder-11"); got != 0 {
		t.Fatalf("hold after settlement = %d, want 0", got)
	}
	again, err := l.Settle("a-13")
	if err != nil {
		t.Fatalf("second Settle failed: %v", err)
	}
	if !again.Settled || again.WinnerID != result.WinnerID || again.Amount != result.Amount {
		t.Fatalf("second settle = %+v, want same conclusion %+v", again, result)
	}
	if got := l.Held("bidder-11"); got != 0 {
		t.Fatalf("hold after repeated settlement = %d, want 0", got)
	}
}

func TestCancelRules(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-14", "seller-15", "item-15", 100, 10, 100)
	if _, err := l.Cancel("a-14", "seller-other"); !errors.Is(err, impl.ErrSellerMismatch) {
		t.Fatalf("wrong seller cancel error = %v, want ErrSellerMismatch", err)
	}
	result, err := l.Cancel("a-14", "seller-15")
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if result.Status != impl.AuctionCancelled || result.Settled {
		t.Fatalf("cancel result = %+v, want cancelled without settlement", result)
	}
	if _, err := l.Cancel("a-14", "seller-15"); !errors.Is(err, impl.ErrAuctionClosed) {
		t.Fatalf("second cancel error = %v, want ErrAuctionClosed", err)
	}
	listAuction(t, l, "a-15", "seller-15", "item-16", 100, 10, 100)
	mustBid(t, l, "a-15", "bidder-12", 100, "request-1")
	if _, err := l.Cancel("a-15", "seller-15"); !errors.Is(err, impl.ErrBidExists) {
		t.Fatalf("cancel with bids error = %v, want ErrBidExists", err)
	}
}

func TestSnapshotRestorePreservesAuctionAndHolds(t *testing.T) {
	l := newAuctionLedger()
	listAuction(t, l, "a-16", "seller-16", "item-17", 100, 10, 100)
	mustBid(t, l, "a-16", "bidder-13", 100, "request-1")
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAuctionLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view := mustAuctionView(t, restored, "a-16")
	if view.HighestBidder != "bidder-13" || view.HighestBid != 100 || view.CloseFrame != 100 {
		t.Fatalf("restored auction = %+v, want highest 100 by bidder-13 closing 100", view)
	}
	if got := restored.Held("bidder-13"); got != 100 {
		t.Fatalf("restored hold = %d, want 100", got)
	}
	if err := restored.AdvanceTo(100); err != nil {
		t.Fatalf("restored AdvanceTo(100) failed: %v", err)
	}
	result, err := restored.Settle("a-16")
	if err != nil {
		t.Fatalf("restored Settle failed: %v", err)
	}
	if !result.Settled || result.WinnerID != "bidder-13" {
		t.Fatalf("restored settle = %+v, want settled by bidder-13", result)
	}
	if err := restored.Restore([]byte("broken-auction-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := mustAuctionView(t, restored, "a-16"); got.Status != impl.AuctionSettled {
		t.Fatalf("status after bad restore = %q, want settled", got.Status)
	}
	if got := restored.Held("bidder-13"); got != 0 {
		t.Fatalf("hold after bad restore = %d, want 0", got)
	}
}
