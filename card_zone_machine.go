package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const (
	rngGolden       uint64 = 0x9E3779B97F4A7C15
	rngMixA         uint64 = 0xBF58476D1CE4E5B9
	rngMixB         uint64 = 0x94D049BB133111EB
	snapshotVersion        = 1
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

// rng is a self-contained splitmix64 stream so shuffle results stay
// deterministic across Go runtime versions.
type rng struct {
	state uint64
}

func newRNG(seed uint64) *rng {
	return &rng{state: seed}
}

func (r *rng) next() uint64 {
	r.state += rngGolden
	z := r.state
	z = (z ^ (z >> 30)) * rngMixA
	z = (z ^ (z >> 27)) * rngMixB
	return z ^ (z >> 31)
}

func (r *rng) intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(r.next() % uint64(n))
}

// deriveSeed binds the shuffle randomness to the configured seed and the
// reshuffle generation (0 for the initial load).
func deriveSeed(base uint64, generation uint64) uint64 {
	return newRNG(base + generation*rngGolden).next()
}

// deterministicShuffle runs Fisher-Yates and returns the final PRNG cursor.
func deterministicShuffle(cards []string, seed uint64) uint64 {
	r := newRNG(seed)
	for i := len(cards) - 1; i > 0; i-- {
		j := r.intn(i + 1)
		cards[i], cards[j] = cards[j], cards[i]
	}
	return r.state
}

func copyStrings(in []string) []string {
	if in == nil {
		return nil
	}
	return append([]string{}, in...)
}

// CardZoneMachine owns the deck, hand, discard and burn zones of one match.
// Deck index 0 is the top of the deck; the hand keeps draw order.
type CardZoneMachine struct {
	cfg ZoneConfig
	mu  sync.Mutex

	loaded bool

	deck    []string
	hand    []string
	discard []string
	burn    []string

	draws      int
	plays      int
	discards   int
	mulligans  int
	reshuffles int
	burns      int
	fatigue    int

	mulliganUsed bool
	rngCursor    uint64
}

// NewCardZoneMachine builds an empty machine with the given limits.
func NewCardZoneMachine(cfg ZoneConfig) *CardZoneMachine {
	return &CardZoneMachine{cfg: cfg}
}

// Config returns the limits the machine was built with.
func (m *CardZoneMachine) Config() ZoneConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// LoadDeck installs the initial card list and shuffles it deterministically.
func (m *CardZoneMachine) LoadDeck(cards []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.loaded {
		return ErrDeckAlreadyLoaded
	}
	if len(cards) == 0 {
		return ErrInvalidDeck
	}
	seen := make(map[string]struct{}, len(cards))
	for _, card := range cards {
		if card == "" {
			return ErrInvalidDeck
		}
		if _, ok := seen[card]; ok {
			return ErrInvalidDeck
		}
		seen[card] = struct{}{}
	}

	deck := copyStrings(cards)
	m.rngCursor = deterministicShuffle(deck, deriveSeed(m.cfg.Seed, 0))
	m.deck = deck
	m.hand = []string{}
	m.discard = []string{}
	m.burn = []string{}
	m.loaded = true
	return nil
}

// Draw moves up to n cards from the deck into the hand; overflow cards go to
// the burn pile. The returned slice only contains cards that entered the hand.
func (m *CardZoneMachine) Draw(n int) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if n <= 0 {
		return nil, ErrInvalidCount
	}
	if !m.loaded {
		return nil, ErrInvalidDeck
	}

	drawn := make([]string, 0, n)
	for ; n > 0; n-- {
		if len(m.deck) == 0 {
			if len(m.discard) > 0 {
				return drawn, ErrReshuffleRequired
			}
			m.fatigue++
			return drawn, ErrDeckExhausted
		}
		if len(m.hand) >= m.cfg.HandLimit {
			// Stop before popping so the unprocessed card stays in the deck.
			if len(m.burn) >= m.cfg.MaxBurn {
				return drawn, ErrBurnLimit
			}
			card := m.deck[0]
			m.deck = m.deck[1:]
			m.burn = append(m.burn, card)
			m.burns++
			continue
		}
		card := m.deck[0]
		m.deck = m.deck[1:]
		m.hand = append(m.hand, card)
		m.draws++
		drawn = append(drawn, card)
	}
	return drawn, nil
}

// Play removes one hand card and moves it to the discard pile.
func (m *CardZoneMachine) Play(handIndex int) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded || handIndex < 0 || handIndex >= len(m.hand) {
		return "", ErrInvalidIndex
	}
	card := m.hand[handIndex]
	m.hand = append(m.hand[:handIndex], m.hand[handIndex+1:]...)
	m.discard = append(m.discard, card)
	m.plays++
	return card, nil
}

// Discard moves one hand card to the discard pile without playing it.
func (m *CardZoneMachine) Discard(handIndex int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded || handIndex < 0 || handIndex >= len(m.hand) {
		return ErrInvalidIndex
	}
	card := m.hand[handIndex]
	m.hand = append(m.hand[:handIndex], m.hand[handIndex+1:]...)
	m.discard = append(m.discard, card)
	m.discards++
	return nil
}

// Mulligan replaces the selected opening hand cards once per deck.
func (m *CardZoneMachine) Mulligan(indices []int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded {
		return ErrInvalidDeck
	}
	if m.mulliganUsed {
		return ErrMulliganUsed
	}
	if len(indices) == 0 {
		return nil
	}

	seen := make(map[int]struct{}, len(indices))
	for _, idx := range indices {
		if idx < 0 || idx >= len(m.hand) {
			return ErrInvalidIndex
		}
		if _, ok := seen[idx]; ok {
			return ErrInvalidIndex
		}
		seen[idx] = struct{}{}
	}

	// Validate replacement supply up front so the move stays atomic.
	if len(m.deck) < len(indices) {
		if len(m.discard) > 0 {
			return ErrReshuffleRequired
		}
		return ErrDeckExhausted
	}

	ordered := copyInts(indices)
	sort.Ints(ordered)
	selected := make([]string, len(ordered))
	for k, idx := range ordered {
		selected[k] = m.hand[idx]
	}
	for k := len(ordered) - 1; k >= 0; k-- {
		idx := ordered[k]
		m.hand = append(m.hand[:idx], m.hand[idx+1:]...)
	}
	m.discard = append(m.discard, selected...)

	for range indices {
		card := m.deck[0]
		m.deck = m.deck[1:]
		m.hand = append(m.hand, card)
	}

	m.mulliganUsed = true
	m.mulligans++
	return nil
}

// Reshuffle moves the discard pile back into the deck when the deck is empty.
// The burn pile is never touched.
func (m *CardZoneMachine) Reshuffle() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.loaded {
		return 0, ErrInvalidDeck
	}
	if len(m.deck) > 0 {
		return 0, ErrDeckNotEmpty
	}
	if m.reshuffles >= m.cfg.MaxReshuffles {
		return 0, ErrReshuffleLimit
	}
	if len(m.discard) == 0 {
		return 0, nil
	}

	m.reshuffles++
	shuffled := m.discard
	m.discard = []string{}
	m.rngCursor = deterministicShuffle(shuffled, deriveSeed(m.cfg.Seed, uint64(m.reshuffles)))
	m.deck = shuffled
	return len(shuffled), nil
}

// Hand returns a copy of the hand in draw order.
func (m *CardZoneMachine) Hand() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyStrings(m.hand)
}

// PeekDeck returns up to n cards from the top of the deck.
func (m *CardZoneMachine) PeekDeck(n int) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n <= 0 {
		return []string{}
	}
	if n > len(m.deck) {
		n = len(m.deck)
	}
	return copyStrings(m.deck[:n])
}

// Sizes returns the sizes of the four zones.
func (m *CardZoneMachine) Sizes() (deck, hand, discard, burn int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.deck), len(m.hand), len(m.discard), len(m.burn)
}

// Stats returns the counters and zone sizes.
func (m *CardZoneMachine) Stats() ZoneStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return ZoneStats{
		Draws:       m.draws,
		Plays:       m.plays,
		Discards:    m.discards,
		Mulligans:   m.mulligans,
		Reshuffles:  m.reshuffles,
		Burns:       m.burns,
		Fatigue:     m.fatigue,
		DeckSize:    len(m.deck),
		HandSize:    len(m.hand),
		DiscardSize: len(m.discard),
		BurnSize:    len(m.burn),
	}
}

// zoneSnapshot is the JSON envelope used by Snapshot and Restore.
type zoneSnapshot struct {
	Version      int      `json:"version"`
	Loaded       bool     `json:"loaded"`
	Deck         []string `json:"deck"`
	Hand         []string `json:"hand"`
	Discard      []string `json:"discard"`
	Burn         []string `json:"burn"`
	Seed         uint64   `json:"seed"`
	RNGCursor    uint64   `json:"rng_cursor"`
	Reshuffles   int      `json:"reshuffles"`
	MulliganUsed bool     `json:"mulligan_used"`
	Draws        int      `json:"draws"`
	Plays        int      `json:"plays"`
	Discards     int      `json:"discards"`
	Mulligans    int      `json:"mulligans"`
	Burns        int      `json:"burns"`
	Fatigue      int      `json:"fatigue"`
}

// Snapshot exports the zones, the deterministic cursor and the counters.
func (m *CardZoneMachine) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := zoneSnapshot{
		Version:      snapshotVersion,
		Loaded:       m.loaded,
		Deck:         copyStrings(m.deck),
		Hand:         copyStrings(m.hand),
		Discard:      copyStrings(m.discard),
		Burn:         copyStrings(m.burn),
		Seed:         m.cfg.Seed,
		RNGCursor:    m.rngCursor,
		Reshuffles:   m.reshuffles,
		MulliganUsed: m.mulliganUsed,
		Draws:        m.draws,
		Plays:        m.plays,
		Discards:     m.discards,
		Mulligans:    m.mulligans,
		Burns:        m.burns,
		Fatigue:      m.fatigue,
	}
	return json.Marshal(&snap)
}

// Restore replaces the whole machine state from a snapshot.
func (m *CardZoneMachine) Restore(data []byte) error {
	var snap zoneSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion || !snap.Loaded ||
		snap.Deck == nil || snap.Hand == nil || snap.Discard == nil || snap.Burn == nil {
		return ErrBadSnapshot
	}
	if snap.Reshuffles < 0 || snap.Draws < 0 || snap.Plays < 0 || snap.Discards < 0 ||
		snap.Mulligans < 0 || snap.Burns < 0 || snap.Fatigue < 0 ||
		snap.Reshuffles > m.cfg.MaxReshuffles ||
		len(snap.Hand) > m.cfg.HandLimit || len(snap.Burn) > m.cfg.MaxBurn {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.loaded = true
	m.deck = copyStrings(snap.Deck)
	m.hand = copyStrings(snap.Hand)
	m.discard = copyStrings(snap.Discard)
	m.burn = copyStrings(snap.Burn)
	m.cfg.Seed = snap.Seed
	m.rngCursor = snap.RNGCursor
	m.reshuffles = snap.Reshuffles
	m.mulliganUsed = snap.MulliganUsed
	m.draws = snap.Draws
	m.plays = snap.Plays
	m.discards = snap.Discards
	m.mulligans = snap.Mulligans
	m.burns = snap.Burns
	m.fatigue = snap.Fatigue
	return nil
}

func copyInts(in []int) []int {
	out := make([]int, len(in))
	copy(out, in)
	return out
}
