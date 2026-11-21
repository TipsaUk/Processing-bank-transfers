package repository

import (
	"context"
	"errors"
	"processing-bank-transfers/internal/model"
)

var (
	ErrAccountNotFound   = errors.New("account not found")
	ErrInsufficientFunds = errors.New("insufficient funds")
)

// Store persists accounts and applies each transfer as a single atomic operation.
type Store interface {
	CreateAccount(ctx context.Context, holder, currency string) (string, error)
	GetBalance(ctx context.Context, accountID string) (float64, error)
	ApplyTransfer(ctx context.Context, from, to string, amount float64) (string, error)
	ListByAccountID(ctx context.Context, accountID string) ([]model.Transaction, error)
}
