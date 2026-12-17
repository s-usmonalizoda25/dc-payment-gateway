package expresspay

import (
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/xml"
)

// VerifySign проверяет подпись запроса: md5 от склеенных полей.
// Сравнение за постоянное время, чтобы по скорости ответа нельзя было
// подбирать подпись посимвольно.
func VerifySign(got string, parts ...string) bool {
	h := md5.New()
	for _, p := range parts {
		h.Write([]byte(p))
	}
	want := hex.EncodeToString(h.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

type Response struct {
	XMLName   xml.Name `xml:"response"`
	OsmpTxnID string   `xml:"osmp_txn_id,omitempty"`
	PrvTxn    string   `xml:"prv_txn,omitempty"`
	Sum       string   `xml:"sum,omitempty"`
	Ccy       string   `xml:"ccy,omitempty"`
	Result    int      `xml:"result"`
	Comment   string   `xml:"comment,omitempty"`
}
