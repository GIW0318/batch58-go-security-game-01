package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch58-go-safety-net-03"
)

var brokerNow = time.Date(2026, 9, 16, 8, 0, 0, 0, time.UTC)

func newBroker() *impl.AcmeOrderBroker {
	b := impl.NewAcmeOrderBroker(impl.BrokerConfig{
		NonceTTL:                   5 * time.Minute,
		OrderTTL:                   30 * time.Minute,
		MaxUnusedNoncesPerAccount:  10,
		MaxPendingOrdersPerAccount: 3,
		MaxIdentifiers:             3,
		AllowedChallenges:          []string{"http-01", "dns-01"},
	})
	b.SetNow(brokerNow)
	return b
}

func brokerWithConfig(change func(*impl.BrokerConfig)) *impl.AcmeOrderBroker {
	cfg := newBroker().Config()
	change(&cfg)
	b := impl.NewAcmeOrderBroker(cfg)
	b.SetNow(brokerNow)
	return b
}

func issueNonce(t *testing.T, b *impl.AcmeOrderBroker, accountID string) impl.Nonce {
	t.Helper()
	nonce, err := b.IssueNonce(accountID)
	if err != nil {
		t.Fatalf("IssueNonce(%q) failed: %v", accountID, err)
	}
	return nonce
}

func orderRequest(accountID, nonce, orderKey string, identifiers ...string) impl.NewOrderRequest {
	return impl.NewOrderRequest{
		AccountID:   accountID,
		Nonce:       nonce,
		OrderKey:    orderKey,
		Identifiers: identifiers,
	}
}

func createOrder(t *testing.T, b *impl.AcmeOrderBroker, accountID, nonce, orderKey string, identifiers ...string) impl.Order {
	t.Helper()
	order, err := b.NewOrder(orderRequest(accountID, nonce, orderKey, identifiers...))
	if err != nil {
		t.Fatalf("NewOrder(%q) failed: %v", orderKey, err)
	}
	return order
}

func readyOrder(t *testing.T, b *impl.AcmeOrderBroker, orderKey string, identifiers ...string) impl.Order {
	t.Helper()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, orderKey, identifiers...)
	for _, authzID := range order.AuthzIDs {
		if _, err := b.CompleteChallenge(authzID, "http-01"); err != nil {
			t.Fatalf("CompleteChallenge(%q) failed: %v", authzID, err)
		}
	}
	updated, ok := b.GetOrder(order.ID)
	if !ok || updated.Status != impl.OrderReady {
		t.Fatalf("order after challenges = %+v, %v; want ready", updated, ok)
	}
	return updated
}

func TestIssueNonceValidatesAndLimits(t *testing.T) {
	b := brokerWithConfig(func(cfg *impl.BrokerConfig) { cfg.MaxUnusedNoncesPerAccount = 2 })
	if _, err := b.IssueNonce(" "); !errors.Is(err, impl.ErrInvalidAccount) {
		t.Fatalf("blank account error = %v, want ErrInvalidAccount", err)
	}
	first := issueNonce(t, b, "account-1")
	second := issueNonce(t, b, "account-1")
	if first.Value == "" || second.Value == "" || first.Value == second.Value {
		t.Fatalf("nonces = %q,%q, want distinct non-empty values", first.Value, second.Value)
	}
	if first.AccountID != "account-1" || !first.ExpiresAt.Equal(brokerNow.Add(5*time.Minute)) {
		t.Fatalf("nonce = %+v, want account-1 expiring in 5 minutes", first)
	}
	if _, err := b.IssueNonce("account-1"); !errors.Is(err, impl.ErrNonceLimit) {
		t.Fatalf("over nonce limit error = %v, want ErrNonceLimit", err)
	}
	if _, err := b.IssueNonce("account-2"); err != nil {
		t.Fatalf("nonce for other account failed: %v", err)
	}
}

func TestNewOrderConsumesNonceOnce(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, "order-key-1", "example.com", "www.example.com")
	if order.ID == "" || order.Status != impl.OrderPending {
		t.Fatalf("order = %+v, want allocated pending order", order)
	}
	if len(order.AuthzIDs) != 2 {
		t.Fatalf("authz count = %d, want 2", len(order.AuthzIDs))
	}
	if _, err := b.NewOrder(orderRequest("account-1", nonce.Value, "order-key-2", "other.example")); !errors.Is(err, impl.ErrNonceUsed) {
		t.Fatalf("replayed nonce error = %v, want ErrNonceUsed", err)
	}
}

func TestNewOrderRejectsWrongAccountNonce(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	if _, err := b.NewOrder(orderRequest("account-2", nonce.Value, "order-key-2", "example.com")); !errors.Is(err, impl.ErrNonceAccount) {
		t.Fatalf("wrong account error = %v, want ErrNonceAccount", err)
	}
	order := createOrder(t, b, "account-1", nonce.Value, "order-key-1", "example.com")
	if order.AccountID != "account-1" {
		t.Fatalf("order account = %q, want account-1", order.AccountID)
	}
}

func TestNewOrderRejectsExpiredNonce(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	b.SetNow(brokerNow.Add(5 * time.Minute))
	if _, err := b.NewOrder(orderRequest("account-1", nonce.Value, "order-key-1", "example.com")); !errors.Is(err, impl.ErrNonceExpired) {
		t.Fatalf("expired nonce error = %v, want ErrNonceExpired", err)
	}
}

func TestNewOrderValidatesIdentifiers(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	if _, err := b.NewOrder(orderRequest("account-1", nonce.Value, "order-empty")); !errors.Is(err, impl.ErrInvalidIdentifiers) {
		t.Fatalf("empty identifiers error = %v, want ErrInvalidIdentifiers", err)
	}
	if _, err := b.NewOrder(orderRequest("account-1", nonce.Value, "order-many", "a.example", "b.example", "c.example", "d.example")); !errors.Is(err, impl.ErrInvalidIdentifiers) {
		t.Fatalf("too many identifiers error = %v, want ErrInvalidIdentifiers", err)
	}
	if _, err := b.NewOrder(orderRequest("account-1", nonce.Value, "order-dup", "a.example", "a.example")); !errors.Is(err, impl.ErrInvalidIdentifiers) {
		t.Fatalf("duplicate identifiers error = %v, want ErrInvalidIdentifiers", err)
	}
	if _, err := b.NewOrder(orderRequest("account-1", nonce.Value, "order-blank", "a.example", " ")); !errors.Is(err, impl.ErrInvalidIdentifiers) {
		t.Fatalf("blank identifier error = %v, want ErrInvalidIdentifiers", err)
	}
	order := createOrder(t, b, "account-1", nonce.Value, "order-good", "a.example", "b.example")
	if len(order.AuthzIDs) != 2 {
		t.Fatalf("authz count after invalid requests = %d, want 2", len(order.AuthzIDs))
	}
}

func TestNewOrderCreatesAuthorizations(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, "order-key", "alpha.example", "beta.example")
	if len(order.Identifiers) != 2 || order.Identifiers[0] != "alpha.example" || order.Identifiers[1] != "beta.example" {
		t.Fatalf("identifiers = %+v, want alpha then beta", order.Identifiers)
	}
	if len(order.AuthzIDs) != 2 {
		t.Fatalf("authz ids = %+v, want 2", order.AuthzIDs)
	}
	for i, authzID := range order.AuthzIDs {
		authz, ok := b.GetAuthorization(authzID)
		if !ok {
			t.Fatalf("authorization %q missing", authzID)
		}
		if authz.Status != impl.AuthzPending || authz.OrderID != order.ID || authz.Identifier != order.Identifiers[i] {
			t.Fatalf("authorization = %+v, want pending for %q", authz, order.Identifiers[i])
		}
	}
	if got := b.PendingOrders("account-1"); got != 1 {
		t.Fatalf("pending orders = %d, want 1", got)
	}
}

func TestNewOrderEnforcesPendingLimit(t *testing.T) {
	b := brokerWithConfig(func(cfg *impl.BrokerConfig) { cfg.MaxPendingOrdersPerAccount = 1 })
	firstNonce := issueNonce(t, b, "account-1")
	createOrder(t, b, "account-1", firstNonce.Value, "order-key-1", "example.com")
	secondNonce := issueNonce(t, b, "account-1")
	if _, err := b.NewOrder(orderRequest("account-1", secondNonce.Value, "order-key-2", "other.example")); !errors.Is(err, impl.ErrOrderLimit) {
		t.Fatalf("over pending limit error = %v, want ErrOrderLimit", err)
	}
	if got := b.PendingOrders("account-1"); got != 1 {
		t.Fatalf("pending orders at limit = %d, want 1", got)
	}
}

func TestCompleteChallengeValidatesInputs(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, "order-key", "example.com")
	if _, err := b.CompleteChallenge("authz-missing", "http-01"); !errors.Is(err, impl.ErrAuthzNotFound) {
		t.Fatalf("unknown authz error = %v, want ErrAuthzNotFound", err)
	}
	if _, err := b.CompleteChallenge(order.AuthzIDs[0], "tls-alpn-01"); !errors.Is(err, impl.ErrInvalidChallenge) {
		t.Fatalf("unsupported challenge error = %v, want ErrInvalidChallenge", err)
	}
	authz, ok := b.GetAuthorization(order.AuthzIDs[0])
	if !ok || authz.Status != impl.AuthzPending {
		t.Fatalf("authz after rejected challenge = %+v, %v; want pending", authz, ok)
	}
}

func TestCompleteChallengeReadiesOrder(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, "order-key", "alpha.example", "beta.example")
	first, err := b.CompleteChallenge(order.AuthzIDs[0], "http-01")
	if err != nil {
		t.Fatalf("first challenge failed: %v", err)
	}
	if first.Status != impl.AuthzValid {
		t.Fatalf("first authz status = %q, want valid", first.Status)
	}
	pending, ok := b.GetOrder(order.ID)
	if !ok || pending.Status != impl.OrderPending {
		t.Fatalf("order after one authz = %+v, %v; want pending", pending, ok)
	}
	second, err := b.CompleteChallenge(order.AuthzIDs[1], "dns-01")
	if err != nil {
		t.Fatalf("second challenge failed: %v", err)
	}
	if second.Status != impl.AuthzValid {
		t.Fatalf("second authz status = %q, want valid", second.Status)
	}
	ready, ok := b.GetOrder(order.ID)
	if !ok || ready.Status != impl.OrderReady {
		t.Fatalf("order after all authz = %+v, %v; want ready", ready, ok)
	}
}

func TestFinalizeRequiresReady(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, "order-key", "example.com")
	if _, err := b.Finalize(order.ID, "csr-1"); !errors.Is(err, impl.ErrOrderNotReady) {
		t.Fatalf("finalize pending order error = %v, want ErrOrderNotReady", err)
	}
	if _, err := b.CompleteChallenge(order.AuthzIDs[0], "http-01"); err != nil {
		t.Fatalf("CompleteChallenge failed: %v", err)
	}
	if _, err := b.Finalize(order.ID, " "); !errors.Is(err, impl.ErrInvalidCsr) {
		t.Fatalf("blank csr error = %v, want ErrInvalidCsr", err)
	}
}

func TestFinalizeIssuesSingleCertificate(t *testing.T) {
	b := newBroker()
	order := readyOrder(t, b, "order-key", "example.com")
	cert, err := b.Finalize(order.ID, "csr-abc")
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if cert.ID == "" || cert.OrderID != order.ID || cert.CSRDigest != "csr-abc" {
		t.Fatalf("certificate = %+v, want bound to order with digest", cert)
	}
	if !cert.IssuedAt.Equal(brokerNow) {
		t.Fatalf("certificate issued at = %v, want %v", cert.IssuedAt, brokerNow)
	}
	valid, ok := b.GetOrder(order.ID)
	if !ok || valid.Status != impl.OrderValid {
		t.Fatalf("order after finalize = %+v, %v; want valid", valid, ok)
	}
	again, err := b.Finalize(order.ID, "csr-abc")
	if !errors.Is(err, impl.ErrOrderAlreadyValid) {
		t.Fatalf("second finalize error = %v, want ErrOrderAlreadyValid", err)
	}
	if again.ID != cert.ID {
		t.Fatalf("second certificate = %q, want original %q", again.ID, cert.ID)
	}
	stored, ok := b.GetCertificate(order.ID)
	if !ok || stored.ID != cert.ID {
		t.Fatalf("stored certificate = %+v, %v; want %q", stored, ok, cert.ID)
	}
}

func TestConcurrentFinalizeSingleWinner(t *testing.T) {
	b := newBroker()
	order := readyOrder(t, b, "order-key", "example.com")
	const workers = 24
	certs := make([]impl.Certificate, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			certs[idx], errs[idx] = b.Finalize(order.ID, "csr-race")
		}(i)
	}
	wg.Wait()
	accepted := 0
	for i := 0; i < workers; i++ {
		switch {
		case errs[i] == nil:
			accepted++
		case errors.Is(errs[i], impl.ErrOrderAlreadyValid):
		default:
			t.Fatalf("worker %d error = %v, want nil or ErrOrderAlreadyValid", i, errs[i])
		}
		if certs[i].ID == "" || certs[i].ID != certs[0].ID {
			t.Fatalf("worker %d certificate = %q, want %q", i, certs[i].ID, certs[0].ID)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted finalizations = %d, want exactly 1", accepted)
	}
	if got := b.Stats().Certificates; got != 1 {
		t.Fatalf("certificate count = %d, want 1", got)
	}
}

func TestSweepExpiredMarksOrders(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, "order-key", "example.com")
	b.SetNow(brokerNow.Add(30 * time.Minute))
	if got := b.SweepExpired(); got != 1 {
		t.Fatalf("SweepExpired = %d, want 1", got)
	}
	expired, ok := b.GetOrder(order.ID)
	if !ok || expired.Status != impl.OrderExpired {
		t.Fatalf("order after sweep = %+v, %v; want expired", expired, ok)
	}
	if _, err := b.Finalize(order.ID, "csr-late"); !errors.Is(err, impl.ErrOrderExpired) {
		t.Fatalf("finalize expired order error = %v, want ErrOrderExpired", err)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, "order-key", "alpha.example", "beta.example")
	if _, err := b.CompleteChallenge(order.AuthzIDs[0], "http-01"); err != nil {
		t.Fatalf("CompleteChallenge failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBroker()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(brokerNow)
	if _, err := restored.NewOrder(orderRequest("account-1", nonce.Value, "order-key-2", "other.example")); !errors.Is(err, impl.ErrNonceUsed) {
		t.Fatalf("replayed nonce after restore error = %v, want ErrNonceUsed", err)
	}
	restoredOrder, ok := restored.GetOrder(order.ID)
	if !ok || restoredOrder.Status != impl.OrderPending {
		t.Fatalf("restored order = %+v, %v; want pending", restoredOrder, ok)
	}
	authz, ok := restored.GetAuthorization(order.AuthzIDs[0])
	if !ok || authz.Status != impl.AuthzValid {
		t.Fatalf("restored authz = %+v, %v; want valid", authz, ok)
	}
	if _, err := restored.CompleteChallenge(order.AuthzIDs[1], "dns-01"); err != nil {
		t.Fatalf("CompleteChallenge after restore failed: %v", err)
	}
	if _, err := restored.Finalize(order.ID, "csr-restored"); err != nil {
		t.Fatalf("Finalize after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newBroker()
	nonce := issueNonce(t, b, "account-1")
	order := createOrder(t, b, "account-1", nonce.Value, "order-key", "example.com")
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := b.GetOrder(order.ID); !ok {
		t.Fatal("order missing after bad restore, want preserved")
	}
	if got := b.PendingOrders("account-1"); got != 1 {
		t.Fatalf("pending orders after bad restore = %d, want 1", got)
	}
}
