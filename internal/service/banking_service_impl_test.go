package service

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"processing-bank-transfers/internal/model"
	"processing-bank-transfers/internal/repository"
)

type stubStore struct {
	create  func(context.Context, string, string) (string, error)
	balance func(context.Context, string) (float64, error)
	apply   func(context.Context, string, string, float64) (string, error)
	history func(context.Context, string) ([]model.Transaction, error)
}

func (s stubStore) CreateAccount(ctx context.Context, holder, currency string) (string, error) {
	return s.create(ctx, holder, currency)
}
func (s stubStore) GetBalance(ctx context.Context, id string) (float64, error) {
	return s.balance(ctx, id)
}
func (s stubStore) ApplyTransfer(ctx context.Context, from, to string, amount float64) (string, error) {
	return s.apply(ctx, from, to, amount)
}
func (s stubStore) ListByAccountID(ctx context.Context, id string) ([]model.Transaction, error) {
	return s.history(ctx, id)
}

func TestCreateAccountAndReadBalance(t *testing.T) {
	ctx := context.Background()
	svc := NewBankingService(stubStore{
		create: func(_ context.Context, holder, currency string) (string, error) {
			if holder != "Alice" || currency != "USD" {
				t.Fatalf("unexpected account: %s %s", holder, currency)
			}
			return "a", nil
		},
		balance: func(_ context.Context, id string) (float64, error) {
			if id == "a" {
				return 0, nil
			}
			return 0, repository.ErrAccountNotFound
		},
	})
	id, err := svc.CreateAccount(ctx, "Alice", "USD")
	if err != nil || id != "a" {
		t.Fatalf("create: %q, %v", id, err)
	}
	balance, err := svc.GetBalance(ctx, id)
	if err != nil || balance != 0 {
		t.Fatalf("balance: %v, %v", balance, err)
	}
	if _, err := svc.GetBalance(ctx, "missing"); !errors.Is(err, repository.ErrAccountNotFound) {
		t.Fatal(err)
	}
}

func TestAccountValidation(t *testing.T) {
	svc := NewBankingService(stubStore{})
	for _, args := range [][2]string{{" ", "USD"}, {"Alice", ""}, {"Alice", "U$D"}} {
		if _, err := svc.CreateAccount(context.Background(), args[0], args[1]); !errors.Is(err, ErrInvalidAccount) {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

func TestTransferValidation(t *testing.T) {
	svc := NewBankingService(stubStore{})
	ctx := context.Background()
	for _, amount := range []float64{0, -1, 0.001, math.NaN(), math.Inf(1), 1e16} {
		if _, err := svc.Transfer(ctx, "a", "b", amount); !errors.Is(err, ErrInvalidAmount) {
			t.Fatalf("amount %v: %v", amount, err)
		}
	}
	if _, err := svc.Transfer(ctx, "a", "a", 1); !errors.Is(err, ErrSourceEqualsTarget) {
		t.Fatal(err)
	}
}

func TestTransferResult(t *testing.T) {
	svc := NewBankingService(stubStore{apply: func(_ context.Context, from, to string, amount float64) (string, error) {
		if from != "a" || to != "b" {
			return "", errors.New("unexpected account")
		}
		if amount > 100 {
			return "", ErrInsufficientFunds
		}
		return "tx", nil
	}})
	ctx := context.Background()
	result, err := svc.Transfer(ctx, "a", "b", 0.29)
	if err != nil || result != (TransferResult{"tx", "completed"}) {
		t.Fatalf("transfer: %+v, %v", result, err)
	}
	if _, err := svc.Transfer(ctx, "a", "b", 101); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatal(err)
	}
}

func TestGetTransactionHistory(t *testing.T) {
	svc := NewBankingService(stubStore{
		balance: func(_ context.Context, id string) (float64, error) {
			if id == "missing" {
				return 0, repository.ErrAccountNotFound
			}
			return 0, nil
		},
		history: func(_ context.Context, id string) ([]model.Transaction, error) {
			if id != "a" {
				t.Fatalf("unexpected account %s", id)
			}
			return []model.Transaction{{ID: "tx"}}, nil
		},
	})
	history, err := svc.GetTransactionHistory(context.Background(), "a")
	if err != nil || len(history) != 1 || history[0].ID != "tx" {
		t.Fatalf("history: %+v, %v", history, err)
	}
	if _, err := svc.GetTransactionHistory(context.Background(), "missing"); !errors.Is(err, repository.ErrAccountNotFound) {
		t.Fatal(err)
	}
}

func TestIndependentTransfersOverlap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	svc := NewBankingService(stubStore{apply: func(ctx context.Context, from, to string, amount float64) (string, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return from, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}})
	done := make(chan error, 2)
	for _, pair := range [][2]string{{"a", "b"}, {"c", "d"}} {
		go func(from, to string) {
			_, err := svc.Transfer(ctx, from, to, 1)
			done <- err
		}(pair[0], pair[1])
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("transfers could not enter the store concurrently")
		}
	}
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
