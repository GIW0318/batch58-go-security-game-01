package task

import (
	"errors"
	"testing"

	impl "gsb/batch58-go-game-dev-05"
)

func newZoneMachine() *impl.CardZoneMachine {
	return impl.NewCardZoneMachine(impl.ZoneConfig{
		HandLimit:     4,
		MaxReshuffles: 2,
		MaxBurn:       3,
		Seed:          20260714,
	})
}

var testDeck = []string{"strike", "guard", "dash", "focus", "spark", "ward", "surge", "calm"}

func TestLoadDeckRejectsEmptyAndDuplicates(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(nil); !errors.Is(err, impl.ErrInvalidDeck) {
		t.Fatalf("empty deck error = %v, want ErrInvalidDeck", err)
	}
	if err := m.LoadDeck([]string{"strike", "strike"}); !errors.Is(err, impl.ErrInvalidDeck) {
		t.Fatalf("duplicate deck error = %v, want ErrInvalidDeck", err)
	}
	if err := m.LoadDeck([]string{"strike", ""}); !errors.Is(err, impl.ErrInvalidDeck) {
		t.Fatalf("blank card error = %v, want ErrInvalidDeck", err)
	}
}

func TestLoadDeckOnlyOnce(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if err := m.LoadDeck(testDeck); !errors.Is(err, impl.ErrDeckAlreadyLoaded) {
		t.Fatalf("second LoadDeck error = %v, want ErrDeckAlreadyLoaded", err)
	}
}

func TestLoadDeckSameSeedDeterministic(t *testing.T) {
	first := newZoneMachine()
	second := newZoneMachine()
	if err := first.LoadDeck(testDeck); err != nil {
		t.Fatalf("first LoadDeck failed: %v", err)
	}
	if err := second.LoadDeck(testDeck); err != nil {
		t.Fatalf("second LoadDeck failed: %v", err)
	}
	if _, err := first.Draw(3); err != nil {
		t.Fatalf("first Draw failed: %v", err)
	}
	if _, err := second.Draw(3); err != nil {
		t.Fatalf("second Draw failed: %v", err)
	}
	firstHand := first.Hand()
	secondHand := second.Hand()
	if len(firstHand) != 3 || len(secondHand) != 3 {
		t.Fatalf("hands = %#v / %#v, want three cards each", firstHand, secondHand)
	}
	for i := range firstHand {
		if firstHand[i] != secondHand[i] {
			t.Fatalf("hands differ at %d: %q vs %q", i, firstHand[i], secondHand[i])
		}
	}
}

func TestDrawRejectsNonPositive(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	for _, n := range []int{0, -1} {
		if _, err := m.Draw(n); !errors.Is(err, impl.ErrInvalidCount) {
			t.Fatalf("Draw(%d) error = %v, want ErrInvalidCount", n, err)
		}
	}
	if deck, hand, _, _ := m.Sizes(); deck != len(testDeck) || hand != 0 {
		t.Fatalf("sizes after rejected draws = %d/%d, want full deck and empty hand", deck, hand)
	}
}

func TestDrawMovesCardsToHand(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	top := m.PeekDeck(2)
	drawn, err := m.Draw(2)
	if err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	if len(drawn) != 2 || len(top) != 2 || drawn[0] != top[0] || drawn[1] != top[1] {
		t.Fatalf("drawn = %#v, peek = %#v; want the top two cards", drawn, top)
	}
	deck, hand, _, _ := m.Sizes()
	if deck != len(testDeck)-2 || hand != 2 {
		t.Fatalf("sizes = deck %d hand %d, want %d/2", deck, hand, len(testDeck)-2)
	}
}

func TestDrawOverflowBurnsRemaining(t *testing.T) {
	m := impl.NewCardZoneMachine(impl.ZoneConfig{HandLimit: 2, MaxReshuffles: 2, MaxBurn: 2, Seed: 7})
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(4); err != nil {
		t.Fatalf("Draw with overflow failed: %v", err)
	}
	_, hand, _, burn := m.Sizes()
	if hand != 2 || burn != 2 {
		t.Fatalf("sizes after overflow = hand %d burn %d, want 2/2", hand, burn)
	}
	deckBefore, _, _, _ := m.Sizes()
	if _, err := m.Draw(1); !errors.Is(err, impl.ErrBurnLimit) {
		t.Fatalf("over burn limit error = %v, want ErrBurnLimit", err)
	}
	deckAfter, _, _, burnAfter := m.Sizes()
	if deckAfter != deckBefore || burnAfter != 2 {
		t.Fatalf("state after burn limit = deck %d burn %d, want deck %d and burn 2", deckAfter, burnAfter, deckBefore)
	}
}

func TestPlayMovesCardToDiscard(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(2); err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	handBefore := m.Hand()
	played, err := m.Play(1)
	if err != nil {
		t.Fatalf("Play failed: %v", err)
	}
	if played != handBefore[1] {
		t.Fatalf("played card = %q, want %q", played, handBefore[1])
	}
	_, hand, discard, _ := m.Sizes()
	if hand != 1 || discard != 1 {
		t.Fatalf("sizes after play = hand %d discard %d, want 1/1", hand, discard)
	}
	if _, err := m.Play(5); !errors.Is(err, impl.ErrInvalidIndex) {
		t.Fatalf("invalid play index error = %v, want ErrInvalidIndex", err)
	}
	if _, handAfter, _, _ := m.Sizes(); handAfter != 1 {
		t.Fatalf("hand after invalid play = %d, want 1", handAfter)
	}
}

func TestDiscardMovesCard(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(2); err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	if err := m.Discard(0); err != nil {
		t.Fatalf("Discard(0) failed: %v", err)
	}
	if err := m.Discard(-1); !errors.Is(err, impl.ErrInvalidIndex) {
		t.Fatalf("Discard(-1) error = %v, want ErrInvalidIndex", err)
	}
	_, hand, discard, _ := m.Sizes()
	if hand != 1 || discard != 1 {
		t.Fatalf("sizes after discard = hand %d discard %d, want 1/1", hand, discard)
	}
}

func TestMulliganReplacesSelectedCard(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(2); err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	if err := m.Mulligan([]int{0}); err != nil {
		t.Fatalf("Mulligan failed: %v", err)
	}
	_, hand, discard, _ := m.Sizes()
	if hand != 2 || discard != 1 {
		t.Fatalf("sizes after mulligan = hand %d discard %d, want 2/1", hand, discard)
	}
	if got := m.Stats().Mulligans; got != 1 {
		t.Fatalf("mulligan counter = %d, want 1", got)
	}
}

func TestMulliganAtomicOnBadIndex(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(2); err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	handBefore := m.Hand()
	if err := m.Mulligan([]int{0, 9}); !errors.Is(err, impl.ErrInvalidIndex) {
		t.Fatalf("bad mulligan error = %v, want ErrInvalidIndex", err)
	}
	handAfter := m.Hand()
	if len(handAfter) != len(handBefore) || handAfter[0] != handBefore[0] || handAfter[1] != handBefore[1] {
		t.Fatalf("hand changed by failed mulligan: %#v -> %#v", handBefore, handAfter)
	}
	if err := m.Mulligan([]int{0}); err != nil {
		t.Fatalf("mulligan after failed attempt error = %v, want success", err)
	}
}

func TestReshuffleRequiresEmptyDeck(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Reshuffle(); !errors.Is(err, impl.ErrDeckNotEmpty) {
		t.Fatalf("Reshuffle with cards error = %v, want ErrDeckNotEmpty", err)
	}
}

func TestReshuffleMovesDiscardAndHonorsLimit(t *testing.T) {
	m := impl.NewCardZoneMachine(impl.ZoneConfig{HandLimit: 3, MaxReshuffles: 1, MaxBurn: 3, Seed: 11})
	deck := []string{"a", "b", "c"}
	if err := m.LoadDeck(deck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(3); err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := m.Play(0); err != nil {
			t.Fatalf("Play failed: %v", err)
		}
	}
	moved, err := m.Reshuffle()
	if err != nil {
		t.Fatalf("first Reshuffle failed: %v", err)
	}
	if moved != 3 {
		t.Fatalf("first Reshuffle returned %d, want 3", moved)
	}
	if deckSize, _, discard, _ := m.Sizes(); deckSize != 3 || discard != 0 {
		t.Fatalf("sizes after reshuffle = deck %d discard %d, want 3/0", deckSize, discard)
	}
	if _, err := m.Draw(3); err != nil {
		t.Fatalf("Draw after reshuffle failed: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := m.Play(0); err != nil {
			t.Fatalf("Play after reshuffle failed: %v", err)
		}
	}
	if _, err := m.Reshuffle(); !errors.Is(err, impl.ErrReshuffleLimit) {
		t.Fatalf("second Reshuffle error = %v, want ErrReshuffleLimit", err)
	}
}

func TestDrawExhaustedFatigue(t *testing.T) {
	m := impl.NewCardZoneMachine(impl.ZoneConfig{HandLimit: 3, MaxReshuffles: 2, MaxBurn: 2, Seed: 3})
	if err := m.LoadDeck([]string{"a", "b", "c"}); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(3); err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	if _, err := m.Draw(1); !errors.Is(err, impl.ErrDeckExhausted) {
		t.Fatalf("exhausted draw error = %v, want ErrDeckExhausted", err)
	}
	if got := m.Stats().Fatigue; got != 1 {
		t.Fatalf("fatigue counter = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesZonesAndOrder(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(3); err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newZoneMachine()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.PeekDeck(2), m.PeekDeck(2); len(got) != len(want) || len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("restored peek = %#v, want %#v", got, want)
	}
	originalDraw, err := m.Draw(1)
	if err != nil {
		t.Fatalf("original Draw failed: %v", err)
	}
	restoredDraw, err := restored.Draw(1)
	if err != nil {
		t.Fatalf("restored Draw failed: %v", err)
	}
	if originalDraw[0] != restoredDraw[0] {
		t.Fatalf("next draw = %q vs %q, want same card", originalDraw[0], restoredDraw[0])
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	m := newZoneMachine()
	if err := m.LoadDeck(testDeck); err != nil {
		t.Fatalf("LoadDeck failed: %v", err)
	}
	if _, err := m.Draw(2); err != nil {
		t.Fatalf("Draw failed: %v", err)
	}
	deckBefore, handBefore, _, _ := m.Sizes()
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	deckAfter, handAfter, _, _ := m.Sizes()
	if deckAfter != deckBefore || handAfter != handBefore {
		t.Fatalf("sizes after bad restore = %d/%d, want %d/%d", deckAfter, handAfter, deckBefore, handBefore)
	}
}
