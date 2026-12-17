-- Зачисления процессингового центра. txn_id — первичный ключ: одно зачисление
-- на одну транзакцию, даже если запросы pay пришли одновременно.
CREATE TABLE IF NOT EXISTS pc_credits (
    txn_id      VARCHAR(50) PRIMARY KEY,
    account     VARCHAR(50) NOT NULL REFERENCES accounts(account),
    amount      NUMERIC(18,2) NOT NULL,
    prv_txn     VARCHAR(50) NOT NULL,
    created_at  TIMESTAMP NOT NULL DEFAULT now()
);

-- Уже проведённые платежи считаем зачисленными, чтобы их повтор не зачислил деньги снова.
INSERT INTO pc_credits (txn_id, account, amount, prv_txn, created_at)
SELECT txn_id, account, amount, COALESCE(prv_txn, ''), created_at
FROM payments
WHERE status = 'Success'
ON CONFLICT (txn_id) DO NOTHING;
