package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the zone machine.
var (
	ErrDeckAlreadyLoaded = errors.New("deck already loaded")
	ErrInvalidDeck       = errors.New("invalid deck")
	ErrInvalidCount      = errors.New("invalid card count")
	ErrInvalidIndex      = errors.New("invalid hand index")
	ErrHandFull          = errors.New("hand is full")
	ErrBurnLimit         = errors.New("burn pile limit reached")
	ErrDeckNotEmpty      = errors.New("deck is not empty")
	ErrReshuffleRequired = errors.New("reshuffle required before drawing")
	ErrReshuffleLimit    = errors.New("reshuffle limit reached")
	ErrDeckExhausted     = errors.New("deck and discard are empty")
	ErrMulliganUsed      = errors.New("mulligan already used")
	ErrBadSnapshot       = errors.New("malformed zone snapshot")
)

// ZoneConfig carries the hard limits and the deterministic seed.
type ZoneConfig struct {
	HandLimit     int
	MaxReshuffles int
	MaxBurn       int
	Seed          uint64
}

// ZoneStats describes the four zones and the counters.
type ZoneStats struct {
	Draws       int
	Plays       int
	Discards    int
	Mulligans   int
	Reshuffles  int
	Burns       int
	Fatigue     int
	DeckSize    int
	HandSize    int
	DiscardSize int
	BurnSize    int
}

// CardZoneMachine owns the deck, hand, discard and burn zones of one match.
type CardZoneMachine struct {
	cfg ZoneConfig
	mu  sync.Mutex
}

// NewCardZoneMachine builds an empty machine with the given limits.
func NewCardZoneMachine(cfg ZoneConfig) *CardZoneMachine {
	return &CardZoneMachine{cfg: cfg}
}

// Config returns the limits the machine was built with.
func (m *CardZoneMachine) Config() ZoneConfig {
	return m.cfg
}

// LoadDeck installs the initial card list and shuffles it deterministically.
func (m *CardZoneMachine) LoadDeck(cards []string) error {
	return errNotImplemented
}

// Draw moves up to n cards from the deck into the hand or the burn pile.
func (m *CardZoneMachine) Draw(n int) ([]string, error) {
	return nil, errNotImplemented
}

// Play removes one hand card and moves it to the discard pile.
func (m *CardZoneMachine) Play(handIndex int) (string, error) {
	return "", errNotImplemented
}

// Discard moves one hand card to the discard pile without playing it.
func (m *CardZoneMachine) Discard(handIndex int) error {
	return errNotImplemented
}

// Mulligan replaces the selected opening hand cards once per deck.
func (m *CardZoneMachine) Mulligan(indices []int) error {
	return errNotImplemented
}

// Reshuffle moves the discard pile back into the deck when the deck is empty.
func (m *CardZoneMachine) Reshuffle() (int, error) {
	return 0, errNotImplemented
}

// Hand returns a copy of the hand in draw order.
func (m *CardZoneMachine) Hand() []string {
	return nil
}

// PeekDeck returns up to n cards from the top of the deck.
func (m *CardZoneMachine) PeekDeck(n int) []string {
	return nil
}

// Sizes returns the sizes of the four zones.
func (m *CardZoneMachine) Sizes() (deck, hand, discard, burn int) {
	return 0, 0, 0, 0
}

// Stats returns the counters and zone sizes.
func (m *CardZoneMachine) Stats() ZoneStats {
	return ZoneStats{}
}

// Snapshot exports the zones, the deterministic cursor and the counters.
func (m *CardZoneMachine) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole machine state from a snapshot.
func (m *CardZoneMachine) Restore(data []byte) error {
	return errNotImplemented
}
