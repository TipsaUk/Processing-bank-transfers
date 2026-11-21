package service

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"

	"processing-bank-transfers/internal/model"
	"processing-bank-transfers/internal/repository"
)

var (
	ErrInvalidAccount     = errors.New("accountHolder is required and currency must be a three-letter code")
	ErrInvalidAmount      = errors.New("amount must be positive and fit NUMERIC(18,2)")
	ErrInsufficientFunds  = repository.ErrInsufficientFunds
	ErrSourceEqualsTarget = errors.New("source and target accounts must be different")
)

type BankingServiceImpl struct {
	store repository.Store
}

func NewBankingService(store repository.Store) *BankingServiceImpl {
	return &BankingServiceImpl{store: store}
}

func (s *BankingServiceImpl) CreateAccount(ctx context.Context, holder, currency string) (string, error) {
	if strings.TrimSpace(holder) == "" || len(currency) != 3 {
		return "", ErrInvalidAccount
	}
	for _, c := range currency {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return "", ErrInvalidAccount
		}
	}
	return s.store.CreateAccount(ctx, holder, currency)
}

func (s *BankingServiceImpl) GetBalance(ctx context.Context, accountID string) (float64, error) {
	return s.store.GetBalance(ctx, accountID)
}

func (s *BankingServiceImpl) Transfer(ctx context.Context, from, to string, amount float64) (TransferResult, error) {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 || amount >= 1e16 {
		return TransferResult{}, ErrInvalidAmount
	}
	_, fraction, _ := strings.Cut(strconv.FormatFloat(amount, 'f', -1, 64), ".")
	if len(fraction) > 2 {
		return TransferResult{}, ErrInvalidAmount
	}
	if from == "" || to == "" {
		return TransferResult{}, repository.ErrAccountNotFound
	}
	if strings.EqualFold(from, to) {
		return TransferResult{}, ErrSourceEqualsTarget
	}

	type outcome struct {
		id  string
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		id, err := s.store.ApplyTransfer(ctx, from, to, amount)
		done <- outcome{id, err}
	}()
	result := <-done
	if result.err != nil {
		return TransferResult{}, result.err
	}
	return TransferResult{TransactionID: result.id, Status: "completed"}, nil
}

func (s *BankingServiceImpl) GetTransactionHistory(ctx context.Context, accountID string) ([]model.Transaction, error) {
	if _, err := s.store.GetBalance(ctx, accountID); err != nil {
		return nil, err
	}
	return s.store.ListByAccountID(ctx, accountID)
}
