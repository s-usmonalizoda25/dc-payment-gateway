package service

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/domain"
	"go.uber.org/zap"
)

// fakeRepo — таблица payments в памяти с тем же поведением, что и SQL.
type fakeRepo struct {
	mu       sync.Mutex
	payments map[string]*domain.Payment
	failMark bool // имитация падения после зачисления, до записи Success
}

func newFakeRepo() *fakeRepo { return &fakeRepo{payments: map[string]*domain.Payment{}} }

func (r *fakeRepo) CreatePending(_ context.Context, p *domain.Payment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.payments[p.TxnID]; ok {
		return domain.ErrTxnAlreadyExist
	}
	cp := *p
	cp.Status = domain.StatusPending
	r.payments[p.TxnID] = &cp
	return nil
}

func (r *fakeRepo) MarkSuccess(_ context.Context, txnID, prvTxn string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failMark {
		return errors.New("db connection lost")
	}
	r.payments[txnID].Status = domain.StatusSuccess
	r.payments[txnID].PrvTxn = prvTxn
	return nil
}

func (r *fakeRepo) DeletePending(_ context.Context, txnID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.payments[txnID]; ok && p.Status == domain.StatusPending {
		delete(r.payments, txnID)
	}
	return nil
}

func (r *fakeRepo) GetByTxnID(_ context.Context, txnID string) (*domain.Payment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.payments[txnID]
	if !ok {
		return nil, nil
	}
	cp := *p
	return &cp, nil
}

// fakePC — процессинг с идемпотентным зачислением, как pc_credits в базе.
type fakePC struct {
	mu       sync.Mutex
	active   map[string]bool
	credited map[string]string // txn_id -> prv_txn
	balance  map[string]int
	calls    int
}

func newFakePC() *fakePC {
	return &fakePC{
		active:   map[string]bool{"acc-1": true, "blocked": false},
		credited: map[string]string{},
		balance:  map[string]int{},
	}
}

func (p *fakePC) CheckAccount(_ context.Context, account string) (*domain.AccountInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.active[account] {
		return nil, domain.ErrAccountNotFound
	}
	return &domain.AccountInfo{Account: account, IsActive: true}, nil
}

func (p *fakePC) Credit(_ context.Context, account, _ string, txnID string) (*domain.PaymentResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if prv, ok := p.credited[txnID]; ok {
		return &domain.PaymentResult{PrvTxn: prv, Status: domain.StatusSuccess}, nil
	}
	if !p.active[account] {
		return nil, domain.ErrAccountNotFound
	}
	p.balance[account] += 100
	p.credited[txnID] = "DC_" + txnID
	return &domain.PaymentResult{PrvTxn: p.credited[txnID], Status: domain.StatusSuccess}, nil
}

func newService() (*PaymentService, *fakeRepo, *fakePC) {
	repo, pc := newFakeRepo(), newFakePC()
	return NewPaymentService(repo, pc, zap.NewNop()), repo, pc
}

func TestProcessPayment_RepeatDoesNotCreditTwice(t *testing.T) {
	svc, _, pc := newService()
	ctx := context.Background()

	first, err := svc.ProcessPayment(ctx, "acc-1", "100", "txn-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.ProcessPayment(ctx, "acc-1", "100", "txn-1")
	if err != nil {
		t.Fatal(err)
	}
	if first.PrvTxn != second.PrvTxn {
		t.Fatalf("repeat must return the first result: %q vs %q", first.PrvTxn, second.PrvTxn)
	}
	if pc.balance["acc-1"] != 100 {
		t.Fatalf("credited twice: balance %d", pc.balance["acc-1"])
	}
}

func TestProcessPayment_ConcurrentSameTxn(t *testing.T) {
	svc, _, pc := newService()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.ProcessPayment(context.Background(), "acc-1", "100", "txn-race"); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if pc.balance["acc-1"] != 100 {
		t.Fatalf("money credited more than once: balance %d", pc.balance["acc-1"])
	}
}

func TestProcessPayment_RetryAfterCrashBetweenCreditAndSave(t *testing.T) {
	svc, repo, pc := newService()
	ctx := context.Background()

	repo.failMark = true
	if _, err := svc.ProcessPayment(ctx, "acc-1", "100", "txn-crash"); !errors.Is(err, domain.ErrInternal) {
		t.Fatalf("want ErrInternal, got %v", err)
	}

	// Сервис «поднялся», ExpressPay повторяет тот же платёж.
	repo.failMark = false
	p, err := svc.ProcessPayment(ctx, "acc-1", "100", "txn-crash")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != domain.StatusSuccess {
		t.Fatalf("status %q", p.Status)
	}
	if pc.balance["acc-1"] != 100 {
		t.Fatalf("retry credited again: balance %d", pc.balance["acc-1"])
	}
}

func TestProcessPayment_AccountNotFound(t *testing.T) {
	svc, repo, _ := newService()

	if _, err := svc.ProcessPayment(context.Background(), "blocked", "100", "txn-b"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Fatalf("want ErrAccountNotFound, got %v", err)
	}
	if p, _ := repo.GetByTxnID(context.Background(), "txn-b"); p != nil {
		t.Fatal("no payment record must stay for a rejected account")
	}
}

func TestProcessPayment_RepeatUsesOriginalAccount(t *testing.T) {
	svc, repo, pc := newService()
	ctx := context.Background()

	repo.failMark = true
	_, _ = svc.ProcessPayment(ctx, "acc-1", "100", "txn-x")
	repo.failMark = false

	// Повтор с тем же txn_id, но другим счётом, не должен зачислить на другой счёт.
	pc.active["acc-2"] = true
	if _, err := svc.ProcessPayment(ctx, "acc-2", "100", "txn-x"); err != nil {
		t.Fatal(err)
	}
	if pc.balance["acc-2"] != 0 {
		t.Fatal("money went to a different account on retry")
	}
}
