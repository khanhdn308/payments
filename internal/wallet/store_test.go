package wallet_test

import (
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/khanhdn308/payments/internal/platform/postgres"
	"github.com/khanhdn308/payments/internal/wallet"
)

func newStore(t *testing.T) *wallet.Store {
	t.Helper()
	dsn := os.Getenv("WALLET_TEST_DATABASE_URL")

	if dsn == "" {
		t.Skip("WALLET_TEST_DATABASE_URL is not set, skipping test")
	}

	pool, err := postgres.NewPool(t.Context(), dsn, 4)
	if err != nil {
		t.Fatalf("failed to connect to database: %v", err)
	}
	t.Cleanup(pool.Close)
	return wallet.NewStore(pool)
}

func newAccount(t *testing.T, s *wallet.Store, name string, side wallet.Direction) uuid.UUID {
	t.Helper()
	owner := uuid.New()
	acc, err := s.CreateAccount(t.Context(), wallet.NewAccount{
		Kind:          wallet.KindWallet,
		OwnerID:       &owner,
		Name:          name,
		Currency:      "USD",
		NormalBalance: side,
	})

	if err != nil {
		t.Fatalf("failed to create account %s: %v", name, err)
	}
	return acc.ID
}

func balance(t *testing.T, s *wallet.Store, id uuid.UUID) int64 {
	t.Helper()
	b, err := s.Balance(t.Context(), id)

	if err != nil {
		t.Fatalf("balance %v", err)
	}
	return b.Balance
}

func TestPostTransaction(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	bank := newAccount(t, s, "bank", wallet.Debit)
	alice := newAccount(t, s, "alice", wallet.Credit)

	tx, err := s.PostTransaction(t.Context(), wallet.NewTransaction{
		Description: "alice deposit $50",
		Postings: []wallet.Posting{
			{AccountID: bank, Direction: wallet.Debit, Amount: 5000, Currency: "USD"},
			{AccountID: alice, Direction: wallet.Credit, Amount: 5000, Currency: "USD"},
		},
	})
	if err != nil {
		t.Fatalf("failed to post transaction: %v", err)
	}

	if got := balance(t, s, bank); got != 5000 {
		t.Errorf("bank balance = %d, expect 5000", got)
	}

	if got := balance(t, s, alice); got != 5000 {
		t.Errorf("alice balance = %d, expect 5000", got)
	}

	entries, err := s.Entries(t.Context(), alice, 0, 10)

	if err != nil {
		t.Fatalf("failed to list entries: %v", err)
	}

	if len(entries) != 1 || entries[0].TransactionID != tx.ID {
		t.Errorf("alice has %d entries, expect 1 in transaction %s", len(entries), tx.ID)
	}

}

func TestPostTransactionRejectsUnbalanced(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	alice := newAccount(t, s, "alice", wallet.Credit)
	bob := newAccount(t, s, "bob", wallet.Credit)

	_, err := s.PostTransaction(t.Context(), wallet.NewTransaction{
		Description: "alice transfer to bob $20",
		Postings: []wallet.Posting{
			{AccountID: alice, Currency: "USD", Direction: wallet.Debit, Amount: 2000},
			{AccountID: bob, Currency: "USD", Direction: wallet.Credit, Amount: 1000},
		},
	})

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("received error %v, expect check_violation (23514) from postgres", err)
	}

	t.Logf("rejected by postgres: %s", pgErr.Message)

	if got := balance(t, s, alice); got != 0 {
		t.Errorf("alice balance = %d, expect 0", got)
	}

	if got := balance(t, s, bob); got != 0 {
		t.Errorf("bob balance = %d, expect 0", got)
	}
}

func TestAccountNotFound(t *testing.T) {
	t.Parallel()
	s := newStore(t)

	_, err := s.Account(t.Context(), uuid.New())
	if !errors.Is(err, wallet.ErrAccountNotFound) {
		t.Fatalf("received error %v, expect ErrAccountNotFound", err)
	}
}
