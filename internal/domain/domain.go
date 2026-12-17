package domain

import (
	"context"
	"errors"
	"time"
)

var (
	ErrAccountNotFound = errors.New("account not found")
	ErrInvalidAmount   = errors.New("invalid amount")
	ErrTxnAlreadyExist = errors.New("transaction already exists")
	ErrInternal        = errors.New("internal processing error")
)

// Статусы платежа в нашей таблице payments.
const (
	// StatusPending — платёж принят, но зачисление ещё не подтверждено.
	// Запись создаётся ДО зачисления: это «замок» на txn_id от параллельных повторов.
	StatusPending = "Pending"
	StatusSuccess = "Success"
)

type AccountInfo struct {
	Account  string  `json:"account"`
	FullName string  `json:"full_name"`
	Balance  float64 `json:"balance"`
	IsActive bool    `json:"is_active"`
}

type PaymentResult struct {
	PrvTxn string
	Status string
}

// ProcessingCenter — процессинговый центр, который хранит балансы.
// Credit обязан быть идемпотентным по txnID: повторный вызов с тем же txnID
// не зачисляет деньги второй раз, а возвращает результат первого зачисления.
type ProcessingCenter interface {
	CheckAccount(ctx context.Context, account string) (*AccountInfo, error)
	Credit(ctx context.Context, account string, amount string, txnID string) (*PaymentResult, error)
}

type Payment struct {
	TxnID     string
	Account   string
	Amount    string
	PrvTxn    string // айди транзакции в процессинге
	Status    string
	CreatedAt time.Time
}

type PaymentRepository interface {
	// CreatePending сохраняет платёж в статусе Pending. Если txn_id уже есть —
	// возвращает ErrTxnAlreadyExist.
	CreatePending(ctx context.Context, payment *Payment) error
	MarkSuccess(ctx context.Context, txnID, prvTxn string) error
	DeletePending(ctx context.Context, txnID string) error
	GetByTxnID(ctx context.Context, txnID string) (*Payment, error)
}

type AccountRepository interface {
	FindByAccount(ctx context.Context, account string) (*AccountInfo, error)
	// CreditOnce зачисляет сумму и записывает txnID в одной транзакции.
	// Если txnID уже зачислен — деньги не трогает и возвращает прежний prvTxn.
	CreditOnce(ctx context.Context, txnID, account, amount, prvTxn string) (string, error)
}
