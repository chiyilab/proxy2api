package service

import (
	"context"
	"strconv"
	"strings"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// 系统级预付费余额：存 settings，单位分。
// value 是 TEXT，加减都在 SQL 里 CAST 成 INTEGER 原子完成，
// 并发请求不会出现读改写丢扣。
const (
	billingBalanceKey      = "billing_balance_cents"
	billingPriceKey        = "billing_price_cents"
	defaultImagePriceCents = 1 // 图一分：默认每张 1 分
	maxTopUpCents          = 100_000_000
	maxImagePriceCents     = 1_000_000
)

func settingInt(q *store.Queries, key string, def int64) int64 {
	row, err := q.GetSetting(context.Background(), key)
	if err != nil {
		return def
	}
	n, err := strconv.ParseInt(strings.TrimSpace(row.Value), 10, 64)
	if err != nil {
		return def
	}
	return n
}

// BillingBalanceCents 当前余额（分）；未配置按 0 处理。
func BillingBalanceCents(q *store.Queries) int64 {
	return settingInt(q, billingBalanceKey, 0)
}

// BillingPriceCents 单张图售价（分）；0 表示不收费。
func BillingPriceCents(q *store.Queries) int64 {
	n := settingInt(q, billingPriceKey, defaultImagePriceCents)
	if n < 0 {
		return defaultImagePriceCents
	}
	return n
}

// ReserveBalance 预扣 cents：余额够才扣，false 表示余额不足。
// 调用方在请求失败时用 RefundBalance 退回。
func ReserveBalance(q *store.Queries, cents int64) (bool, error) {
	if cents <= 0 {
		return true, nil
	}
	ctx := context.Background()
	if err := q.EnsureSetting(ctx, store.EnsureSettingParams{Key: billingBalanceKey, Value: "0"}); err != nil {
		return false, err
	}
	delta := strconv.FormatInt(cents, 10)
	n, err := q.SpendSettingInt(ctx, store.SpendSettingIntParams{
		Value: delta, Key: billingBalanceKey, Value_2: delta,
	})
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// RefundBalance 把预扣的余额退回（生图失败/客户端断流）。
func RefundBalance(q *store.Queries, cents int64) {
	if cents <= 0 {
		return
	}
	_ = q.AddSettingInt(context.Background(), store.AddSettingIntParams{
		Value: strconv.FormatInt(cents, 10), Key: billingBalanceKey,
	})
}

// ---- SystemSvc 计费配置 ----

func (s *SystemSvc) Billing() (dto.BillingView, error) {
	return dto.BillingView{
		BalanceCents: BillingBalanceCents(s.DB.Q),
		PriceCents:   BillingPriceCents(s.DB.Q),
	}, nil
}

func (s *SystemSvc) TopUp(d dto.TopUpBillingDto) (dto.BillingView, error) {
	if d.AmountCents <= 0 {
		return dto.BillingView{}, fun.Error(4001, "充值金额必须大于 0")
	}
	if d.AmountCents > maxTopUpCents {
		return dto.BillingView{}, fun.Error(4001, "单次充值金额过大")
	}
	ctx := context.Background()
	if err := s.DB.Q.EnsureSetting(ctx, store.EnsureSettingParams{Key: billingBalanceKey, Value: "0"}); err != nil {
		return dto.BillingView{}, err
	}
	if err := s.DB.Q.AddSettingInt(ctx, store.AddSettingIntParams{
		Value: strconv.FormatInt(d.AmountCents, 10), Key: billingBalanceKey,
	}); err != nil {
		return dto.BillingView{}, err
	}
	return s.Billing()
}

func (s *SystemSvc) SaveBillingPrice(d dto.SaveBillingPriceDto) (dto.BillingView, error) {
	if d.PriceCents < 0 || d.PriceCents > maxImagePriceCents {
		return dto.BillingView{}, fun.Error(4001, "单价必须在 0 到 1000000 分之间")
	}
	if err := s.DB.Q.UpsertSetting(context.Background(), store.UpsertSettingParams{
		Key: billingPriceKey, Value: strconv.FormatInt(d.PriceCents, 10),
	}); err != nil {
		return dto.BillingView{}, err
	}
	return s.Billing()
}
