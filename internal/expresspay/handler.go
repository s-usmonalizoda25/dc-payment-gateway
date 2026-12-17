package expresspay

import (
	"crypto/subtle"
	"encoding/xml"
	"errors"
	"net/http"
	"strconv"

	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/domain"
	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/service"
	"go.uber.org/zap"
)

// Коды результата протокола ExpressPay.
const (
	resultOK          = 0
	resultInternal    = 1
	resultBadFormat   = 4
	resultNoAccount   = 5
	resultBadSignOrID = 13
)

type Handler struct {
	svc      *service.PaymentService
	login    string
	password string
	logger   *zap.Logger
}

func NewHandler(svc *service.PaymentService, login, password string, logger *zap.Logger) *Handler {
	return &Handler{
		svc:      svc,
		login:    login,
		password: password,
		logger:   logger,
	}
}

// authorized проверяет и логин, и подпись. Раньше логин из запроса только
// подставлялся в подпись, а с настроенным EXPRESSPAY_LOGIN не сравнивался.
func (h *Handler) authorized(login, sign string, parts ...string) bool {
	loginOK := subtle.ConstantTimeCompare([]byte(login), []byte(h.login)) == 1
	signOK := VerifySign(sign, parts...)
	return loginOK && signOK
}

func validAmount(amount string) bool {
	v, err := strconv.ParseFloat(amount, 64)
	return err == nil && v > 0
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	command := query.Get("command")
	login := query.Get("login")
	txnID := query.Get("txn_id")
	account := query.Get("account")
	amount := query.Get("sum")
	ccy := query.Get("ccy")
	sign := query.Get("sign")

	switch command {
	case "check":
		if !h.authorized(login, sign, login, h.password) {
			h.write(w, Response{OsmpTxnID: txnID, Result: resultBadSignOrID, Comment: "Error sign"})
			return
		}
		h.handleCheck(w, r, txnID, account, amount)

	case "pay":
		if !h.authorized(login, sign, login, txnID, account, h.password) {
			h.write(w, Response{OsmpTxnID: txnID, Result: resultBadSignOrID, Comment: "Error sign"})
			return
		}
		h.handlePay(w, r, account, amount, txnID, ccy)

	default:
		h.write(w, Response{OsmpTxnID: txnID, Result: resultBadFormat, Comment: "Unknown command"})
	}
}

func (h *Handler) handleCheck(w http.ResponseWriter, r *http.Request, txnID, account, amount string) {
	// Сумма в check необязательна, но если передана — должна быть корректной.
	if amount != "" && !validAmount(amount) {
		h.write(w, Response{OsmpTxnID: txnID, Result: resultBadFormat, Comment: "Invalid sum format"})
		return
	}

	_, err := h.svc.CheckAccount(r.Context(), account)
	if err != nil {
		if errors.Is(err, domain.ErrAccountNotFound) {
			h.write(w, Response{OsmpTxnID: txnID, Result: resultNoAccount, Comment: "Account not found"})
			return
		}
		h.logger.Error("check failed", zap.String("txn_id", txnID), zap.Error(err))
		h.write(w, Response{OsmpTxnID: txnID, Result: resultInternal, Comment: "Internal error"})
		return
	}

	h.write(w, Response{
		OsmpTxnID: txnID,
		Result:    resultOK,
		Comment:   "OK",
		Sum:       amount,
	})
}

func (h *Handler) handlePay(w http.ResponseWriter, r *http.Request, account, amount, txnID, ccy string) {
	if txnID == "" || !validAmount(amount) {
		h.write(w, Response{OsmpTxnID: txnID, Result: resultBadFormat, Comment: "Invalid sum format"})
		return
	}

	res, err := h.svc.ProcessPayment(r.Context(), account, amount, txnID)
	if err != nil {
		if errors.Is(err, domain.ErrAccountNotFound) {
			h.write(w, Response{OsmpTxnID: txnID, Result: resultNoAccount, Comment: "Account not found"})
			return
		}
		h.write(w, Response{OsmpTxnID: txnID, Result: resultInternal, Comment: "Internal error"})
		return
	}

	h.write(w, Response{
		OsmpTxnID: txnID,
		PrvTxn:    res.PrvTxn,
		Result:    resultOK,
		Comment:   "OK",
		Sum:       amount,
		Ccy:       ccy,
	})
}

func (h *Handler) write(w http.ResponseWriter, resp Response) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_, _ = w.Write([]byte(xml.Header))
	_ = enc.Encode(resp)
}
