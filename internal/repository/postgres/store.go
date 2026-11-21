package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"

	"processing-bank-transfers/internal/model"
	"processing-bank-transfers/internal/repository"
)

type Store struct {
	db *sql.DB
}

func New(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) CreateAccount(ctx context.Context, holder, currency string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO accounts (id, account_holder, balance, currency)
		VALUES (gen_random_uuid(), $1, 0, $2) RETURNING id`, holder, currency).Scan(&id)
	return id, err
}

func accountError(err error) error {
	var pgErr *pq.Error
	if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &pgErr) && pgErr.Code == "22P02") {
		return repository.ErrAccountNotFound
	}
	return err
}

func (s *Store) GetBalance(ctx context.Context, accountID string) (float64, error) {
	var balance float64
	err := s.db.QueryRowContext(ctx, "SELECT balance FROM accounts WHERE id = $1", accountID).Scan(&balance)
	return balance, accountError(err)
}

func (s *Store) ApplyTransfer(ctx context.Context, from, to string, amount float64) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	// Lock both rows in stable order, including transfers in opposite directions.
	var locked int
	err = tx.QueryRowContext(ctx, `
		SELECT count(*) FROM (
			SELECT id FROM accounts WHERE id IN ($1, $2) ORDER BY id FOR UPDATE
		) AS locked_accounts`, from, to).Scan(&locked)
	if err != nil {
		return "", accountError(err)
	}
	if locked != 2 {
		return "", repository.ErrAccountNotFound
	}

	debit, err := tx.ExecContext(ctx, `
		UPDATE accounts SET balance = balance - $2
		WHERE id = $1 AND balance >= $2`, from, amount)
	if err != nil {
		return "", err
	}
	count, err := debit.RowsAffected()
	if err != nil {
		return "", err
	}
	if count == 0 {
		return "", repository.ErrInsufficientFunds
	}
	if _, err = tx.ExecContext(ctx, "UPDATE accounts SET balance = balance + $2 WHERE id = $1", to, amount); err != nil {
		return "", err
	}

	var id string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO transactions (id, from_account, to_account, amount, status, created_at)
		VALUES (gen_random_uuid(), $1, $2, $3, 'completed', CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
		RETURNING id`, from, to, amount).Scan(&id)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

func (s *Store) ListByAccountID(ctx context.Context, accountID string) ([]model.Transaction, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, from_account, to_account, amount, created_at, status
		FROM transactions WHERE from_account = $1 OR to_account = $1
		ORDER BY created_at DESC, id`, accountID)
	if err != nil {
		return nil, accountError(err)
	}
	defer rows.Close()

	history := make([]model.Transaction, 0)
	for rows.Next() {
		var tx model.Transaction
		if err := rows.Scan(&tx.ID, &tx.FromAccount, &tx.ToAccount, &tx.Amount, &tx.Timestamp, &tx.Status); err != nil {
			return nil, err
		}
		history = append(history, tx)
	}
	return history, rows.Err()
}
