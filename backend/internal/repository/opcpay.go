package repository

import (
	"context"
	"time"

	"yingce/backend/internal/model"
)

// 一人付本地账本。业务编号先落库，网络请求后只更新同一条记录。

func (r *Repository) OpcpayPurchaseByAction(ctx context.Context, userID string, actionID string) (*model.OpcpayPurchase, error) {
	var item model.OpcpayPurchase
	err := r.db.WithContext(ctx).Where("user_id = ? AND action_id = ?", userID, actionID).First(&item).Error
	return &item, err
}

func (r *Repository) OpcpayPurchaseByBusinessNo(ctx context.Context, userID string, businessNo string) (*model.OpcpayPurchase, error) {
	var item model.OpcpayPurchase
	err := r.db.WithContext(ctx).Where("user_id = ? AND business_no = ?", userID, businessNo).First(&item).Error
	return &item, err
}

func (r *Repository) CreateOpcpayPurchase(ctx context.Context, item *model.OpcpayPurchase) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *Repository) SaveOpcpayPurchase(ctx context.Context, item *model.OpcpayPurchase) error {
	item.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Model(&model.OpcpayPurchase{}).Where("id = ?", item.ID).Select(
		"status", "purchase_url", "purchase_qr_code", "expire_time", "confirmed", "message", "reason_code",
		"quota_amount", "upstream_status", "transaction_status", "transaction_checked_at", "last_error",
		"credited_at", "credited_microcredits", "raw_response", "updated_at",
	).Updates(item).Error
}

func (r *Repository) RecentOpcpayPurchases(ctx context.Context, userID string, limit int) ([]model.OpcpayPurchase, error) {
	items := make([]model.OpcpayPurchase, 0)
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("created_at desc, id desc").Limit(limit).Find(&items).Error
	return items, err
}

// UncreditedPaidOpcpayPurchases 找出已经确认付款、但还没同步到站内积分的购买。
// userID 为空时用于一次性补账，非空时只补当前用户。
func (r *Repository) UncreditedPaidOpcpayPurchases(ctx context.Context, userID string) ([]model.OpcpayPurchase, error) {
	items := make([]model.OpcpayPurchase, 0)
	query := r.db.WithContext(ctx).Where("confirmed = ? AND transaction_status = ? AND credited_at IS NULL", true, "PAID")
	if userID != "" {
		query = query.Where("user_id = ?", userID)
	}
	err := query.Order("created_at asc, id asc").Limit(200).Find(&items).Error
	return items, err
}

func (r *Repository) OpcpayConsumptionByAction(ctx context.Context, userID string, actionID string) (*model.OpcpayConsumption, error) {
	var item model.OpcpayConsumption
	err := r.db.WithContext(ctx).Where("user_id = ? AND action_id = ?", userID, actionID).First(&item).Error
	return &item, err
}

func (r *Repository) OpcpayConsumptionByBusinessNo(ctx context.Context, userID string, businessNo string) (*model.OpcpayConsumption, error) {
	var item model.OpcpayConsumption
	err := r.db.WithContext(ctx).Where("user_id = ? AND business_no = ?", userID, businessNo).First(&item).Error
	return &item, err
}

func (r *Repository) CreateOpcpayConsumption(ctx context.Context, item *model.OpcpayConsumption) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *Repository) SaveOpcpayConsumption(ctx context.Context, item *model.OpcpayConsumption) error {
	item.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Model(&model.OpcpayConsumption{}).Where("id = ?", item.ID).Select(
		"status", "confirmed", "consume_status", "consume_order_id", "remaining", "message", "reason_code",
		"last_error", "raw_response", "updated_at",
	).Updates(item).Error
}

func (r *Repository) RecentOpcpayConsumptions(ctx context.Context, userID string, limit int) ([]model.OpcpayConsumption, error) {
	items := make([]model.OpcpayConsumption, 0)
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("created_at desc, id desc").Limit(limit).Find(&items).Error
	return items, err
}
