package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/domain"
)

type PostgresRepository struct {
	db *sql.DB
}

func NewPostgresRepository(db *sql.DB) *PostgresRepository {
	return &PostgresRepository{
		db: db,
	}
}

func (r *PostgresRepository) CreatePending(ctx context.Context, p *domain.Payment) error {
	const query = `
		INSERT INTO payments (txn_id, account, amount, status, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (txn_id) DO NOTHING;
	`
	res, err := r.db.ExecContext(ctx, query, p.TxnID, p.Account, p.Amount, domain.StatusPending, p.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert payment: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return domain.ErrTxnAlreadyExist
	}
	return nil
}

func (r *PostgresRepository) MarkSuccess(ctx context.Context, txnID, prvTxn string) error {
	const query = `UPDATE payments SET status = $2, prv_txn = $3 WHERE txn_id = $1;`
	if _, err := r.db.ExecContext(ctx, query, txnID, domain.StatusSuccess, prvTxn); err != nil {
		return fmt.Errorf("mark payment success: %w", err)
	}
	return nil
}

// DeletePending убирает незавершённый платёж, если зачисление не состоялось
// (например, счёт заблокировали), чтобы повтор с тем же txn_id прошёл проверку заново.
func (r *PostgresRepository) DeletePending(ctx context.Context, txnID string) error {
	const query = `DELETE FROM payments WHERE txn_id = $1 AND status = $2;`
	if _, err := r.db.ExecContext(ctx, query, txnID, domain.StatusPending); err != nil {
		return fmt.Errorf("delete pending payment: %w", err)
	}
	return nil
}

func (r *PostgresRepository) GetByTxnID(ctx context.Context, txnID string) (*domain.Payment, error) {
	const query = `
		SELECT txn_id, account, amount, prv_txn, status, created_at
		FROM payments
		WHERE txn_id = $1;
	`
	p := &domain.Payment{}
	var prvTxn sql.NullString

	err := r.db.QueryRowContext(ctx, query, txnID).Scan(
		&p.TxnID,
		&p.Account,
		&p.Amount,
		&prvTxn,
		&p.Status,
		&p.CreatedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	if prvTxn.Valid {
		p.PrvTxn = prvTxn.String
	}

	return p, nil
}
