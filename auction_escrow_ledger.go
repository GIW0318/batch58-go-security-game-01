package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// AuctionEscrowLedger owns auctions, bidder holds and idempotent settlement.
type AuctionEscrowLedger struct {
	cfg AuctionConfig
	mu  sync.Mutex
}

// NewAuctionEscrowLedger builds an empty ledger with the given limits.
func NewAuctionEscrowLedger(cfg AuctionConfig) *AuctionEscrowLedger {
	return &AuctionEscrowLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *AuctionEscrowLedger) Config() AuctionConfig {
	return l.cfg
}

// Frame returns the current frame.
func (l *AuctionEscrowLedger) Frame() int64 {
	return 0
}

// AdvanceTo moves the frame forward.
func (l *AuctionEscrowLedger) AdvanceTo(frame int64) error {
	return errNotImplemented
}

// List opens one auction and escrows its item.
func (l *AuctionEscrowLedger) List(req ListingRequest) (AuctionView, error) {
	return AuctionView{}, errNotImplemented
}

// Bid places one bid and moves the hold to the new amount.
func (l *AuctionEscrowLedger) Bid(auctionID, bidderID string, amount int64, requestID string) (BidReceipt, error) {
	return BidReceipt{}, errNotImplemented
}

// Cancel closes one auction without bids.
func (l *AuctionEscrowLedger) Cancel(auctionID, sellerID string) (AuctionResult, error) {
	return AuctionResult{}, errNotImplemented
}

// Settle concludes one auction once its close frame is reached.
func (l *AuctionEscrowLedger) Settle(auctionID string) (AuctionResult, error) {
	return AuctionResult{}, errNotImplemented
}

// SettleDue settles every auction whose close frame has been reached.
func (l *AuctionEscrowLedger) SettleDue() int {
	return 0
}

// Lookup returns the current view of one auction.
func (l *AuctionEscrowLedger) Lookup(auctionID string) (AuctionView, bool) {
	return AuctionView{}, false
}

// Held returns the total amount currently held for one bidder.
func (l *AuctionEscrowLedger) Held(bidderID string) int64 {
	return 0
}

// OpenCount returns the number of auctions still open.
func (l *AuctionEscrowLedger) OpenCount() int {
	return 0
}

// Snapshot exports auctions, holds and bid request receipts.
func (l *AuctionEscrowLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *AuctionEscrowLedger) Restore(data []byte) error {
	return errNotImplemented
}
