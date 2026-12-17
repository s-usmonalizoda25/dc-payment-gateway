package service

import (
	"context"
	"errors"
	"time"

	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/domain"
	"go.uber.org/zap"
)

type PaymentService struct {
	repo   domain.PaymentRepository
	proc   domain.ProcessingCenter
	logger *zap.Logger
}

func NewPaymentService(repo domain.PaymentRepository, proc domain.ProcessingCenter, logger *zap.Logger) *PaymentService {
	return &PaymentService{
		repo:   repo,
		proc:   proc,
		logger: logger,
	}
}

func (s *PaymentService) CheckAccount(ctx context.Context, account string) (*domain.AccountInfo, error) {
	return s.proc.CheckAccount(ctx, account)
}

// ProcessPayment проводит платёж ровно один раз для одного txn_id.
//
//  1. Уже проведён (Success) — возвращаем прежний результат, деньги не трогаем.
//  2. Записи нет — создаём её в статусе Pending (первичный ключ txn_id не даст
//     создать вторую запись параллельным запросом).
//  3. Зачисляем через процессинг. Зачисление само идемпотентно по txn_id, поэтому
//     повтор после сбоя (запись Pending осталась) не зачислит деньги второй раз.
//  4. Отмечаем платёж Success.
func (s *PaymentService) ProcessPayment(ctx context.Context, account string, amount string, txnID string) (*domain.Payment, error) {
	log := s.logger.With(zap.String("txn_id", txnID), zap.String("account", account))
	log.Info("processing payment request", zap.String("amount", amount))

	existing, err := s.repo.GetByTxnID(ctx, txnID)
	if err != nil {
		log.Error("failed to check existing payment", zap.Error(err))
		return nil, domain.ErrInternal
	}
	if existing != nil && existing.Status == domain.StatusSuccess {
		log.Info("transaction already processed")
		return existing, nil
	}

	payment := existing
	if payment == nil {
		if _, err := s.proc.CheckAccount(ctx, account); err != nil {
			return nil, s.mapErr(log, "account check failed", err)
		}

		payment = &domain.Payment{
			TxnID:     txnID,
			Account:   account,
			Amount:    amount,
			Status:    domain.StatusPending,
			CreatedAt: time.Now(),
		}
		err := s.repo.CreatePending(ctx, payment)
		if errors.Is(err, domain.ErrTxnAlreadyExist) {
			// Параллельный запрос с тем же txn_id успел создать запись. Продолжаем
			// с ней: зачисление идемпотентно, двойного зачисления не будет.
			payment, err = s.repo.GetByTxnID(ctx, txnID)
			if err == nil && payment == nil {
				err = errors.New("payment disappeared after conflict")
			}
		}
		if err != nil {
			log.Error("failed to create pending payment", zap.Error(err))
			return nil, domain.ErrInternal
		}
		if payment.Status == domain.StatusSuccess {
			return payment, nil
		}
	}

	// Повтор с тем же txn_id должен относиться к тому же счёту и сумме,
	// иначе зачисляем то, что записано в первом запросе.
	result, err := s.proc.Credit(ctx, payment.Account, payment.Amount, txnID)
	if err != nil {
		if errors.Is(err, domain.ErrAccountNotFound) {
			// Счёт заблокировали между проверкой и зачислением: снимаем «замок»,
			// чтобы повтор мог пройти заново.
			if delErr := s.repo.DeletePending(ctx, txnID); delErr != nil {
				log.Error("failed to delete pending payment", zap.Error(delErr))
			}
		}
		return nil, s.mapErr(log, "processing center credit failed", err)
	}

	if err := s.repo.MarkSuccess(ctx, txnID, result.PrvTxn); err != nil {
		// Деньги уже зачислены. Повтор запроса найдёт Pending, процессинг вернёт
		// тот же prvTxn без второго зачисления, и статус будет исправлен.
		log.Error("failed to mark payment success", zap.Error(err))
		return nil, domain.ErrInternal
	}

	payment.PrvTxn = result.PrvTxn
	payment.Status = domain.StatusSuccess
	log.Info("payment completed successfully", zap.String("prv_txn", result.PrvTxn))
	return payment, nil
}

// mapErr оставляет понятные протоколу ошибки, остальные логирует и прячет.
func (s *PaymentService) mapErr(log *zap.Logger, msg string, err error) error {
	if errors.Is(err, domain.ErrAccountNotFound) {
		return domain.ErrAccountNotFound
	}
	log.Error(msg, zap.Error(err))
	return domain.ErrInternal
}
