package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// Sentinel errors reported by the auction escrow ledger.
var (
	ErrInvalidListing  = errors.New("invalid auction listing")
	ErrInvalidConfig   = errors.New("invalid auction config")
	ErrAuctionExists   = errors.New("auction already exists")
	ErrSellerBudget    = errors.New("seller open auction budget exhausted")
	ErrAuctionNotFound = errors.New("auction not found")
	ErrInvalidBid      = errors.New("invalid bid")
	ErrAuctionClosed   = errors.New("auction closed")
	ErrSellerBid       = errors.New("seller cannot bid")
	ErrSellerMismatch  = errors.New("seller mismatch")
	ErrBidTooLow       = errors.New("bid below required amount")
	ErrHoldBudget      = errors.New("bidder hold budget insufficient")
	ErrBidExists       = errors.New("auction already has bids")
	ErrAuctionOpen     = errors.New("auction still open")
	ErrRequestConflict = errors.New("bid request id conflict")
	ErrFrameRegression = errors.New("frame regression")
	ErrBadSnapshot     = errors.New("malformed auction snapshot")
)

// Auction status values.
const (
	AuctionOpen      = "open"
	AuctionSettled   = "settled"
	AuctionCancelled = "cancelled"
	AuctionUnsold    = "unsold"
)

// AuctionConfig carries the hold budget, seller budget and extension limits.
type AuctionConfig struct {
	MaxHoldPerBidder      int64
	MaxOpenPerSeller      int
	ExtensionWindowFrames int64
	ExtensionFrames       int64
	MaxExtensions         int
}

// ListingRequest is one auction to open.
type ListingRequest struct {
	AuctionID      string
	SellerID       string
	ItemID         string
	StartBid       int64
	MinIncrement   int64
	DurationFrames int64
}

// AuctionView is the queryable state of one auction.
type AuctionView struct {
	AuctionID     string
	SellerID      string
	ItemID        string
	Status        string
	StartBid      int64
	MinIncrement  int64
	HighestBid    int64
	HighestBidder string
	CloseFrame    int64
	Extensions    int
	OpenedFrame   int64
}

// BidReceipt is the result of one accepted bid.
type BidReceipt struct {
	AuctionID  string
	BidderID   string
	Amount     int64
	Frame      int64
	CloseFrame int64
	Hold       int64
	Replay     bool
}

// AuctionResult is the conclusion of cancellation or settlement.
type AuctionResult struct {
	AuctionID string
	Status    string
	WinnerID  string
	Amount    int64
	Frame     int64
	Settled   bool
}

// auctionState is the mutable internal record of one auction.
type auctionState struct {
	AuctionID     string                `json:"auction_id"`
	SellerID      string                `json:"seller_id"`
	ItemID        string                `json:"item_id"`
	Status        string                `json:"status"`
	StartBid      int64                 `json:"start_bid"`
	MinIncrement  int64                 `json:"min_increment"`
	HighestBid    int64                 `json:"highest_bid"`
	HighestBidder string                `json:"highest_bidder"`
	CloseFrame    int64                 `json:"close_frame"`
	Extensions    int                   `json:"extensions"`
	OpenedFrame   int64                 `json:"opened_frame"`
	Result        *AuctionResult        `json:"result,omitempty"`
	Requests      map[string]BidReceipt `json:"requests,omitempty"`
}

func (a *auctionState) view() AuctionView {
	return AuctionView{
		AuctionID:     a.AuctionID,
		SellerID:      a.SellerID,
		ItemID:        a.ItemID,
		Status:        a.Status,
		StartBid:      a.StartBid,
		MinIncrement:  a.MinIncrement,
		HighestBid:    a.HighestBid,
		HighestBidder: a.HighestBidder,
		CloseFrame:    a.CloseFrame,
		Extensions:    a.Extensions,
		OpenedFrame:   a.OpenedFrame,
	}
}

// ledgerSnapshot is the serialized form of the whole ledger.
type ledgerSnapshot struct {
	Frame    int64                    `json:"frame"`
	Auctions map[string]*auctionState `json:"auctions"`
	Holds    map[string]int64         `json:"holds"`
}

// AuctionEscrowLedger owns auctions, bidder holds and idempotent settlement.
type AuctionEscrowLedger struct {
	cfg        AuctionConfig
	mu         sync.Mutex
	frame      int64
	auctions   map[string]*auctionState
	holds      map[string]int64
	sellerOpen map[string]int
}

// NewAuctionEscrowLedger builds an empty ledger with the given limits.
func NewAuctionEscrowLedger(cfg AuctionConfig) *AuctionEscrowLedger {
	return &AuctionEscrowLedger{
		cfg:        cfg,
		auctions:   make(map[string]*auctionState),
		holds:      make(map[string]int64),
		sellerOpen: make(map[string]int),
	}
}

// Config returns the limits the ledger was built with.
func (l *AuctionEscrowLedger) Config() AuctionConfig {
	return l.cfg
}

// Frame returns the current frame.
func (l *AuctionEscrowLedger) Frame() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.frame
}

// AdvanceTo moves the frame forward.
func (l *AuctionEscrowLedger) AdvanceTo(frame int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if frame < l.frame {
		return ErrFrameRegression
	}
	l.frame = frame
	return nil
}

// List opens one auction and escrows its item.
func (l *AuctionEscrowLedger) List(req ListingRequest) (AuctionView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if req.AuctionID == "" || req.SellerID == "" || req.ItemID == "" ||
		req.StartBid < 1 || req.MinIncrement < 1 || req.DurationFrames < 1 {
		return AuctionView{}, ErrInvalidListing
	}
	if _, ok := l.auctions[req.AuctionID]; ok {
		return AuctionView{}, ErrAuctionExists
	}
	if l.cfg.MaxOpenPerSeller > 0 && l.sellerOpen[req.SellerID] >= l.cfg.MaxOpenPerSeller {
		return AuctionView{}, ErrSellerBudget
	}
	a := &auctionState{
		AuctionID:    req.AuctionID,
		SellerID:     req.SellerID,
		ItemID:       req.ItemID,
		Status:       AuctionOpen,
		StartBid:     req.StartBid,
		MinIncrement: req.MinIncrement,
		CloseFrame:   l.frame + req.DurationFrames,
		OpenedFrame:  l.frame,
		Requests:     make(map[string]BidReceipt),
	}
	l.auctions[a.AuctionID] = a
	l.sellerOpen[a.SellerID]++
	return a.view(), nil
}

// Bid places one bid and moves the hold to the new amount.
func (l *AuctionEscrowLedger) Bid(auctionID, bidderID string, amount int64, requestID string) (BidReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.auctions[auctionID]
	if !ok {
		return BidReceipt{}, ErrAuctionNotFound
	}
	if bidderID == "" || requestID == "" || amount <= 0 {
		return BidReceipt{}, ErrInvalidBid
	}
	if first, ok := a.Requests[requestID]; ok {
		if first.BidderID != bidderID || first.Amount != amount {
			return BidReceipt{}, ErrRequestConflict
		}
		replay := first
		replay.Replay = true
		return replay, nil
	}
	if a.Status != AuctionOpen || l.frame >= a.CloseFrame {
		return BidReceipt{}, ErrAuctionClosed
	}
	if bidderID == a.SellerID {
		return BidReceipt{}, ErrSellerBid
	}
	if a.HighestBidder == "" {
		if amount < a.StartBid {
			return BidReceipt{}, ErrBidTooLow
		}
	} else if amount < a.HighestBid+a.MinIncrement {
		return BidReceipt{}, ErrBidTooLow
	}
	var ownPrevious int64
	if bidderID == a.HighestBidder {
		ownPrevious = a.HighestBid
	}
	newHold := l.holds[bidderID] - ownPrevious + amount
	if l.cfg.MaxHoldPerBidder > 0 && newHold > l.cfg.MaxHoldPerBidder {
		return BidReceipt{}, ErrHoldBudget
	}
	if a.HighestBidder != "" && a.HighestBidder != bidderID {
		l.releaseHold(a.HighestBidder, a.HighestBid)
	}
	l.holds[bidderID] = newHold
	a.HighestBid = amount
	a.HighestBidder = bidderID
	if l.cfg.ExtensionWindowFrames > 0 && l.cfg.ExtensionFrames > 0 &&
		a.Extensions < l.cfg.MaxExtensions &&
		l.frame >= a.CloseFrame-l.cfg.ExtensionWindowFrames {
		a.CloseFrame += l.cfg.ExtensionFrames
		a.Extensions++
	}
	receipt := BidReceipt{
		AuctionID:  auctionID,
		BidderID:   bidderID,
		Amount:     amount,
		Frame:      l.frame,
		CloseFrame: a.CloseFrame,
		Hold:       newHold,
	}
	a.Requests[requestID] = receipt
	return receipt, nil
}

// releaseHold subtracts amount from one bidder's escrowed hold.
func (l *AuctionEscrowLedger) releaseHold(bidderID string, amount int64) {
	remaining := l.holds[bidderID] - amount
	if remaining <= 0 {
		delete(l.holds, bidderID)
		return
	}
	l.holds[bidderID] = remaining
}

// Cancel closes one auction without bids.
func (l *AuctionEscrowLedger) Cancel(auctionID, sellerID string) (AuctionResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.auctions[auctionID]
	if !ok {
		return AuctionResult{}, ErrAuctionNotFound
	}
	if sellerID != a.SellerID {
		return AuctionResult{}, ErrSellerMismatch
	}
	if a.Status != AuctionOpen {
		return AuctionResult{}, ErrAuctionClosed
	}
	if a.HighestBidder != "" {
		return AuctionResult{}, ErrBidExists
	}
	a.Status = AuctionCancelled
	result := AuctionResult{
		AuctionID: auctionID,
		Status:    AuctionCancelled,
		Frame:     l.frame,
	}
	a.Result = &result
	l.sellerOpen[a.SellerID]--
	return result, nil
}

// Settle concludes one auction once its close frame is reached.
func (l *AuctionEscrowLedger) Settle(auctionID string) (AuctionResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.auctions[auctionID]
	if !ok {
		return AuctionResult{}, ErrAuctionNotFound
	}
	return l.settleLocked(a)
}

// settleLocked concludes one auction; terminal results are returned as-is.
func (l *AuctionEscrowLedger) settleLocked(a *auctionState) (AuctionResult, error) {
	if a.Result != nil {
		return *a.Result, nil
	}
	if l.frame < a.CloseFrame {
		return AuctionResult{}, ErrAuctionOpen
	}
	var result AuctionResult
	if a.HighestBidder == "" {
		a.Status = AuctionUnsold
		result = AuctionResult{
			AuctionID: a.AuctionID,
			Status:    AuctionUnsold,
			Frame:     l.frame,
		}
	} else {
		a.Status = AuctionSettled
		l.releaseHold(a.HighestBidder, a.HighestBid)
		result = AuctionResult{
			AuctionID: a.AuctionID,
			Status:    AuctionSettled,
			WinnerID:  a.HighestBidder,
			Amount:    a.HighestBid,
			Frame:     l.frame,
			Settled:   true,
		}
	}
	a.Result = &result
	l.sellerOpen[a.SellerID]--
	return result, nil
}

// SettleDue settles every auction whose close frame has been reached.
func (l *AuctionEscrowLedger) SettleDue() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	settled := 0
	for _, a := range l.auctions {
		if a.Status != AuctionOpen || l.frame < a.CloseFrame {
			continue
		}
		if _, err := l.settleLocked(a); err == nil {
			settled++
		}
	}
	return settled
}

// Lookup returns the current view of one auction.
func (l *AuctionEscrowLedger) Lookup(auctionID string) (AuctionView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.auctions[auctionID]
	if !ok {
		return AuctionView{}, false
	}
	return a.view(), true
}

// Held returns the total amount currently held for one bidder.
func (l *AuctionEscrowLedger) Held(bidderID string) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.holds[bidderID]
}

// OpenCount returns the number of auctions still open.
func (l *AuctionEscrowLedger) OpenCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := 0
	for _, a := range l.auctions {
		if a.Status == AuctionOpen {
			count++
		}
	}
	return count
}

// Snapshot exports auctions, holds and bid request receipts.
func (l *AuctionEscrowLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	snap := ledgerSnapshot{
		Frame:    l.frame,
		Auctions: l.auctions,
		Holds:    l.holds,
	}
	return json.Marshal(snap)
}

// Restore replaces the whole ledger state from a snapshot.
func (l *AuctionEscrowLedger) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap ledgerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Auctions == nil {
		snap.Auctions = make(map[string]*auctionState)
	}
	if snap.Holds == nil {
		snap.Holds = make(map[string]int64)
	}
	sellerOpen := make(map[string]int)
	for id, a := range snap.Auctions {
		if a == nil || a.AuctionID != id {
			return ErrBadSnapshot
		}
		if a.Requests == nil {
			a.Requests = make(map[string]BidReceipt)
		}
		if a.Status == AuctionOpen {
			sellerOpen[a.SellerID]++
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.frame = snap.Frame
	l.auctions = snap.Auctions
	l.holds = snap.Holds
	l.sellerOpen = sellerOpen
	return nil
}
