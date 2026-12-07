-- +goose Up
-- Module 5 (FR-05, QR-02, QR-04, QR-12):
-- 1. Add 'cashier' role to giki_sports.user_roles for counter cash top-ups.
-- 2. Create giki_sports.payment_topup_intents for PaymentGateway / JazzCash top-up lifecycle and idempotency.

ALTER TABLE giki_sports.user_roles
    DROP CONSTRAINT IF EXISTS chk_user_roles_role_valid;

ALTER TABLE giki_sports.user_roles
    ADD CONSTRAINT chk_user_roles_role_valid CHECK (
        role IN ('student', 'faculty', 'cashier', 'sports_director', 'super_admin')
    );

CREATE TABLE IF NOT EXISTS giki_sports.payment_topup_intents (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL,
    provider VARCHAR(32) NOT NULL,
    txn_ref_no VARCHAR(64) NOT NULL,
    amount_paisa BIGINT NOT NULL,
    currency VARCHAR(10) NOT NULL DEFAULT 'PKR',
    status VARCHAR(20) NOT NULL DEFAULT 'PENDING',
    gateway_rrn VARCHAR(64),
    response_code VARCHAR(32),
    response_message TEXT,
    wallet_transaction_id UUID,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT fk_payment_intents_user FOREIGN KEY (user_id) REFERENCES giki_sports.users(id) ON DELETE RESTRICT,
    CONSTRAINT fk_payment_intents_wallet_tx FOREIGN KEY (wallet_transaction_id) REFERENCES giki_sports.wallet_transactions(id) ON DELETE RESTRICT,
    CONSTRAINT uq_payment_intents_txn_ref_no UNIQUE (txn_ref_no),
    CONSTRAINT chk_payment_intents_provider_nonempty CHECK (length(trim(provider)) > 0),
    CONSTRAINT chk_payment_intents_txn_ref_nonempty CHECK (length(trim(txn_ref_no)) > 0),
    CONSTRAINT chk_payment_intents_amount_positive CHECK (amount_paisa > 0),
    CONSTRAINT chk_payment_intents_status_valid CHECK (status IN ('PENDING', 'SUCCEEDED', 'FAILED')),
    CONSTRAINT chk_payment_intents_updated_after_created CHECK (updated_at >= created_at)
);

CREATE INDEX IF NOT EXISTS idx_payment_intents_user_created
    ON giki_sports.payment_topup_intents (user_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS giki_sports.payment_topup_intents RESTRICT;

ALTER TABLE giki_sports.user_roles
    DROP CONSTRAINT IF EXISTS chk_user_roles_role_valid;

ALTER TABLE giki_sports.user_roles
    ADD CONSTRAINT chk_user_roles_role_valid CHECK (
        role IN ('student', 'faculty', 'sports_director', 'super_admin')
    );
