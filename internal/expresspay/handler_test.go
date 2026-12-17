package expresspay

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/domain"
	"github.com/s-usmonalizoda25/dc-payment-gateway/internal/service"
	"go.uber.org/zap"
)

const (
	testLogin    = "test-login"
	testPassword = "test-password"
)

func md5hex(parts ...string) string {
	h := md5.New()
	for _, p := range parts {
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestVerifySign(t *testing.T) {
	sign := md5hex("a", "b")
	if !VerifySign(sign, "a", "b") {
		t.Fatal("valid sign rejected")
	}
	if VerifySign(sign, "a", "c") || VerifySign("", "a", "b") {
		t.Fatal("invalid sign accepted")
	}
}

// Простейшие репозиторий и процессинг для проверки HTTP-слоя.
type memRepo struct{ payments map[string]*domain.Payment }

func (r *memRepo) CreatePending(_ context.Context, p *domain.Payment) error {
	r.payments[p.TxnID] = p
	return nil
}
func (r *memRepo) MarkSuccess(_ context.Context, txnID, prv string) error {
	r.payments[txnID].Status, r.payments[txnID].PrvTxn = domain.StatusSuccess, prv
	return nil
}
func (r *memRepo) DeletePending(_ context.Context, txnID string) error {
	delete(r.payments, txnID)
	return nil
}
func (r *memRepo) GetByTxnID(_ context.Context, txnID string) (*domain.Payment, error) {
	return r.payments[txnID], nil
}

type memPC struct{}

func (memPC) CheckAccount(_ context.Context, account string) (*domain.AccountInfo, error) {
	if account != "992900000000" {
		return nil, domain.ErrAccountNotFound
	}
	return &domain.AccountInfo{Account: account, IsActive: true}, nil
}
func (memPC) Credit(_ context.Context, _, _, txnID string) (*domain.PaymentResult, error) {
	return &domain.PaymentResult{PrvTxn: "DC_" + txnID, Status: domain.StatusSuccess}, nil
}

func newHandler() *Handler {
	svc := service.NewPaymentService(&memRepo{payments: map[string]*domain.Payment{}}, memPC{}, zap.NewNop())
	return NewHandler(svc, testLogin, testPassword, zap.NewNop())
}

func call(t *testing.T, h *Handler, q url.Values) Response {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test.asp?"+q.Encode(), nil))
	var resp Response
	if err := xml.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("bad xml: %v", err)
	}
	return resp
}

func payQuery(login, account, sum string) url.Values {
	return url.Values{
		"command": {"pay"},
		"login":   {login},
		"txn_id":  {"1001"},
		"account": {account},
		"sum":     {sum},
		"sign":    {md5hex(login, "1001", account, testPassword)},
	}
}

func TestPay(t *testing.T) {
	tests := []struct {
		name string
		q    url.Values
		want int
	}{
		{"ok", payQuery(testLogin, "992900000000", "10.50"), resultOK},
		{"unknown account", payQuery(testLogin, "000", "10"), resultNoAccount},
		{"bad sum", payQuery(testLogin, "992900000000", "-5"), resultBadFormat},
		// Регрессия: раньше подходил любой логин с правильной под него подписью.
		{"foreign login with matching sign", payQuery("someone-else", "992900000000", "10"), resultBadSignOrID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := call(t, newHandler(), tt.q).Result; got != tt.want {
				t.Fatalf("result %d, want %d", got, tt.want)
			}
		})
	}

	t.Run("wrong sign", func(t *testing.T) {
		q := payQuery(testLogin, "992900000000", "10")
		q.Set("sign", md5hex("nope"))
		if got := call(t, newHandler(), q).Result; got != resultBadSignOrID {
			t.Fatalf("result %d", got)
		}
	})
}

func TestCheck(t *testing.T) {
	q := url.Values{
		"command": {"check"},
		"login":   {testLogin},
		"txn_id":  {"1"},
		"account": {"992900000000"},
		"sign":    {md5hex(testLogin, testPassword)},
	}
	if got := call(t, newHandler(), q).Result; got != resultOK {
		t.Fatalf("result %d", got)
	}

	q.Set("sum", "abc")
	if got := call(t, newHandler(), q).Result; got != resultBadFormat {
		t.Fatalf("bad sum: result %d", got)
	}
}

func TestUnknownCommand(t *testing.T) {
	if got := call(t, newHandler(), url.Values{"command": {"refund"}}).Result; got != resultBadFormat {
		t.Fatalf("result %d", got)
	}
}
