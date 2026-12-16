package wallet

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/google/uuid"

	"github.com/khanhdn308/payments/internal/platform/apperr"
)

const SettlementAccount = "settlement"

// Maximum amount transfer within a single transaction
const MaxAmount = 100_000_100

var ErrWalletNotFound = fmt.Errorf("wallet %w", apperr.ErrNotFound)

type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type Service struct {
	store *Store
}

func NewService(store *Store) *Service {
	return &Service{store: store}
}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func (s *Service) CreateWallet(ctx context.Context, ownerID, currency string) (Account, error) {
	var v apperr.ValidationError
	owner, err := uuid.Parse(ownerID)
	if err != nil || owner == uuid.Nil {
		v.Add("owner_id", "must be uuid")
	}
	if !currencyCode.MatchString(currency) {
		v.Add("currencyCode", "must be a valid ISO 4217 code")
	}
	if err := v.Err(); err != nil {
		return Account{}, err
	}

	_, err = s.store.SystemAccount(ctx, SettlementAccount, currency)
	if errors.Is(err, ErrAccountNotFound) {
		v.Add(currency, "unsupported currency")
		return Account{}, v.Err()
	}
	if err != nil {
		return Account{}, err
	}
	acc, err := s.store.CreateAccount(ctx, NewAccount{
		Kind:          KindWallet,
		OwnerID:       &owner,
		Name:          currency + " wallet",
		Currency:      currency,
		NormalBalance: Credit,
	})

	if errors.Is(err, ErrAccountExists) {
		return Account{}, fmt.Errorf("%w: owner already has a %s wallet", apperr.ErrConflict, currency)
	}

	return acc, err
}

func (s *Service) Wallet(ctx context.Context, id uuid.UUID) (Account, error) {
	acc, err := s.store.Account(ctx, id)
	if errors.Is(err, ErrAccountNotFound) || (err == nil && acc.Kind != KindWallet) {
		return Account{}, ErrAccountNotFound
	}
	return acc, err
}

func (s *Service) Balance(ctx context.Context, id uuid.UUID) (AccountBalance, error) {
	if _, err := s.Wallet(ctx, id); err != nil {
		return AccountBalance{}, err
	}
	return s.store.Balance(ctx, id)
}

func (s *Service) Deposit(ctx context.Context, walletID uuid.UUID, amount Money) (Transaction, error) {
	var v apperr.ValidationError
	switch {
	case amount.Amount <= 0:
		v.Add("amount", "must be a positive number of minor units, ex: 1050")
	case amount.Amount > MaxAmount:
		v.Add("amount", fmt.Sprintf("must be less than %d", MaxAmount))
	}
	w, err := s.Wallet(ctx, walletID)
	if err != nil {
		return Transaction{}, err
	}
	settlement, err := s.store.SystemAccount(ctx, SettlementAccount, w.Currency)
	if err != nil {
		return Transaction{}, fmt.Errorf("settlement account for %s: %v", w.Currency, err)
	}

	return s.store.PostTransaction(ctx, NewTransaction{
		Description: "deposit",
		Postings: []Posting{
			{AccountID: settlement.ID, Direction: Debit, Amount: amount.Amount, Currency: w.Currency},
			{AccountID: w.ID, Direction: Credit, Amount: amount.Amount, Currency: w.Currency},
		},
	})
}

const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

type EntryPage struct {
	Entries    []Entry
	NextCursor string
}

func (s *Service) Entries(ctx context.Context, walletID uuid.UUID, cursor string, limit int) (EntryPage, error) {
	var v apperr.ValidationError
	if limit < 1 || limit > MaxPageSize {
		v.Add("limit", fmt.Sprintf("must be within 1 and %d", MaxPageSize))
	}
	before, err := decodeCursor(cursor)
	if err != nil {
		v.Add("cursor", "invalid cursor")
	}
	if err := v.Err(); err != nil {
		return EntryPage{}, err
	}
	if _, err := s.Wallet(ctx, walletID); err != nil {
		return EntryPage{}, err
	}

	entries, err := s.store.Entries(ctx, walletID, before, int32(limit+1))

	if err != nil {
		return EntryPage{}, err
	}

	page := EntryPage{Entries: entries}
	if len(entries) > limit {
		page.Entries = entries[:limit]
		page.NextCursor = encodeCursor(entries[limit-1].ID)
	}
	return page, nil
}

func encodeCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

// TODO: Add HTTP handler
func decodeCursor(cursor string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(string(b), 10, 64)
}
