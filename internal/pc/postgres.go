package pc

import (
	"context"
	"fmt"
	"time"

	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/domain"
)

type PostgresPC struct {
	accounts domain.AccountRepository
}

func NewPostgresPC(accounts domain.AccountRepository) *PostgresPC {
	return &PostgresPC{
		accounts: accounts,
	}
}

func (p *PostgresPC) CheckAccount(ctx context.Context, account string) (*domain.AccountInfo, error) {
	acc, err := p.accounts.FindByAccount(ctx, account)
	if err != nil {
		return nil, err
	}
	if !acc.IsActive {
		return nil, domain.ErrAccountNotFound
	}
	return acc, nil
}

// Credit идемпотентен по txnID: повторный вызов вернёт prvTxn первого зачисления.
func (p *PostgresPC) Credit(ctx context.Context, account, amount, txnID string) (*domain.PaymentResult, error) {
	prvTxn, err := p.accounts.CreditOnce(ctx, txnID, account, amount, fmt.Sprintf("DC_%d", time.Now().UnixNano()))
	if err != nil {
		return nil, err
	}

	return &domain.PaymentResult{
		PrvTxn: prvTxn,
		Status: domain.StatusSuccess,
	}, nil
}
