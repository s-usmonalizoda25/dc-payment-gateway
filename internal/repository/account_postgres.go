package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/domain"
)

type AccountPostgresRepository struct {
	db *sql.DB
}

func NewAccountPostgresRepository(db *sql.DB) *AccountPostgresRepository {
	return &AccountPostgresRepository{
		db: db,
	}
}

func (r *AccountPostgresRepository) FindByAccount(ctx context.Context, account string) (*domain.AccountInfo, error) {
	const query = `
		SELECT account, full_name, balance, is_active
		FROM accounts WHERE account = $1;
	`

	a := &domain.AccountInfo{}
	err := r.db.QueryRowContext(ctx, query, account).Scan(
		&a.Account, &a.FullName, &a.Balance, &a.IsActive,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrAccountNotFound
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

// CreditOnce — зачисление «ровно один раз».
//
// Раньше баланс увеличивался отдельным UPDATE, а запись о платеже сохранялась
// после него. Два одновременных pay с одним txn_id оба проходили проверку
// «платежа ещё нет» и оба зачисляли деньги. Теперь txn_id записывается в
// pc_credits в той же транзакции, что и UPDATE баланса: первичный ключ не даст
// вставить его дважды, а вторая транзакция дождётся первой и увидит конфликт.
func (r *AccountPostgresRepository) CreditOnce(ctx context.Context, txnID, account, amount, prvTxn string) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin tx: %w", err)
	}
	// После успешного Commit откат ничего не делает, поэтому его можно звать всегда.
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO pc_credits (txn_id, account, amount, prv_txn)
		VALUES ($1, $2, $3::numeric, $4)
		ON CONFLICT (txn_id) DO NOTHING;
	`, txnID, account, amount, prvTxn)
	if err != nil {
		return "", fmt.Errorf("insert credit: %w", err)
	}

	inserted, err := res.RowsAffected()
	if err != nil {
		return "", err
	}
	if inserted == 0 {
		// Этот txn_id уже зачислен раньше — возвращаем прежний результат.
		var existing string
		if err := tx.QueryRowContext(ctx,
			`SELECT prv_txn FROM pc_credits WHERE txn_id = $1`, txnID,
		).Scan(&existing); err != nil {
			return "", fmt.Errorf("select existing credit: %w", err)
		}
		return existing, nil
	}

	res, err = tx.ExecContext(ctx, `
		UPDATE accounts
		SET balance = balance + $1::numeric
		WHERE account = $2 AND is_active = true;
	`, amount, account)
	if err != nil {
		return "", fmt.Errorf("update balance: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return "", err
	}
	if rows == 0 {
		// Откат уберёт и запись в pc_credits.
		return "", domain.ErrAccountNotFound
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return prvTxn, nil
}
