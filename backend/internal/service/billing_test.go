package service

import (
	"path/filepath"
	"testing"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
)

func newTestDB(t *testing.T) *platform.DB {
	t.Helper()
	db := &platform.DB{Cfg: &config.Config{
		SQLitePath: filepath.Join(t.TempDir(), "test.db"),
		JWTSecret:  "test-jwt",
		DataSecret: "test-data-secret",
	}}
	if err := db.New(); err != nil {
		t.Fatal(err)
	}
	return db
}

// 余额默认 0：没充值前预扣失败；充值后可扣、失败可退、余额不足不扣。
func TestBillingReserveRefund(t *testing.T) {
	db := newTestDB(t)
	svc := &SystemSvc{DB: db}

	if got := BillingPriceCents(db.Q); got != 1 {
		t.Fatalf("default price = %d, want 1", got)
	}
	if ok, err := ReserveBalance(db.Q, 1); err != nil || ok {
		t.Fatalf("reserve on empty balance = %v, %v; want false, nil", ok, err)
	}

	if _, err := svc.TopUp(dto.TopUpBillingDto{AmountCents: 500}); err != nil {
		t.Fatal(err)
	}
	if got := BillingBalanceCents(db.Q); got != 500 {
		t.Fatalf("balance after topup = %d, want 500", got)
	}

	if ok, err := ReserveBalance(db.Q, 100); err != nil || !ok {
		t.Fatalf("reserve 100 = %v, %v; want true, nil", ok, err)
	}
	if got := BillingBalanceCents(db.Q); got != 400 {
		t.Fatalf("balance after reserve = %d, want 400", got)
	}
	RefundBalance(db.Q, 100)
	if got := BillingBalanceCents(db.Q); got != 500 {
		t.Fatalf("balance after refund = %d, want 500", got)
	}

	if ok, err := ReserveBalance(db.Q, 501); err != nil || ok {
		t.Fatalf("reserve over balance = %v, %v; want false, nil", ok, err)
	}
	if got := BillingBalanceCents(db.Q); got != 500 {
		t.Fatalf("failed reserve changed balance = %d, want 500", got)
	}
}

func TestBillingPriceUpdate(t *testing.T) {
	db := newTestDB(t)
	svc := &SystemSvc{DB: db}

	if _, err := svc.SaveBillingPrice(dto.SaveBillingPriceDto{PriceCents: 25}); err != nil {
		t.Fatal(err)
	}
	v, err := svc.Billing()
	if err != nil {
		t.Fatal(err)
	}
	if v.PriceCents != 25 || v.BalanceCents != 0 {
		t.Fatalf("billing = %+v, want price 25 balance 0", v)
	}
	if _, err := svc.SaveBillingPrice(dto.SaveBillingPriceDto{PriceCents: -1}); err == nil {
		t.Fatal("negative price should be rejected")
	}
	if _, err := svc.TopUp(dto.TopUpBillingDto{AmountCents: 0}); err == nil {
		t.Fatal("zero topup should be rejected")
	}
}
