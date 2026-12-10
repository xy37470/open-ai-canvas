package model

import "time"

// 一人付（opcpay）的本地账本：一份业务编号对应一次上游请求。
// 业务编号必须在发起网络请求前落库，超时/重启后只能用它恢复，不能换号重试。

type OpcpayPurchaseStatus string
type OpcpayConsumptionStatus string

const (
	// OpcpayPurchaseCreated 已落库、尚未拿到上游结果。
	OpcpayPurchaseCreated OpcpayPurchaseStatus = "created"
	// OpcpayPurchaseReady 上游已返回支付链接/二维码，但绝不代表已付款。
	OpcpayPurchaseReady  OpcpayPurchaseStatus = "ready"
	OpcpayPurchaseFailed OpcpayPurchaseStatus = "failed"
	// OpcpayPurchaseUnknown 网络超时或上游未确认，必须用原编号查询。
	OpcpayPurchaseUnknown OpcpayPurchaseStatus = "unknown"

	// OpcpayConsumptionPending 已落库、尚未核销。
	OpcpayConsumptionPending OpcpayConsumptionStatus = "pending"
	// OpcpayConsumptionSucceeded 只有上游 SUCCEEDED 且 confirmed=true 才允许进入。
	OpcpayConsumptionSucceeded  OpcpayConsumptionStatus = "succeeded"
	OpcpayConsumptionProcessing OpcpayConsumptionStatus = "processing"
	OpcpayConsumptionFailed     OpcpayConsumptionStatus = "failed"
	OpcpayConsumptionUnknown    OpcpayConsumptionStatus = "unknown"
)

type OpcpayPurchase struct {
	ID string `json:"id" gorm:"primaryKey;size:36"`
	// BusinessNo 是提交给上游的 idempotency_key，也是本地唯一业务编号。
	BusinessNo string `json:"businessNo" gorm:"size:80;uniqueIndex"`
	// ActionID 是客户端的一次操作编号；同一用户重复点击必须复用同一条记录。
	ActionID string `json:"actionId" gorm:"size:80;index;uniqueIndex:idx_opcpay_purchase_user_action,priority:2"`
	UserID   string `json:"userId" gorm:"size:36;index;uniqueIndex:idx_opcpay_purchase_user_action,priority:1"`

	SKUID       string `json:"skuId" gorm:"size:120;index"`
	PlanName    string `json:"planName" gorm:"size:160"`
	Price       string `json:"price" gorm:"size:40"`
	Currency    string `json:"currency" gorm:"size:12"`
	QuotaUnit   string `json:"quotaUnit" gorm:"size:12"`
	QuotaAmount int    `json:"quotaAmount" gorm:"not null;default:0"`

	Status         OpcpayPurchaseStatus `json:"status" gorm:"size:24;index"`
	PurchaseURL    string               `json:"purchaseUrl" gorm:"size:1200"`
	PurchaseQRCode string               `json:"purchaseQrCode" gorm:"type:text"`
	ExpireTime     string               `json:"expireTime" gorm:"size:80"`
	Confirmed      bool                 `json:"confirmed" gorm:"not null;default:false"`
	Message        string               `json:"message" gorm:"size:600"`
	ReasonCode     string               `json:"reasonCode" gorm:"size:100"`

	// 上游购买请求状态（READY/FAILED/UNKNOWN）与经服务端验签的支付状态（PAID/PENDING/REFUNDED/UNKNOWN）。
	UpstreamStatus       string `json:"upstreamStatus" gorm:"size:24"`
	TransactionStatus    string `json:"transactionStatus" gorm:"size:24;index"`
	TransactionCheckedAt string `json:"transactionCheckedAt" gorm:"size:80"`
	LastError            string `json:"lastError" gorm:"size:600"`
	// 付款确认后把一人付积分同步到站内积分；同一业务编号只入账一次。
	CreditedAt           *time.Time `json:"creditedAt,omitempty"`
	CreditedMicrocredits int64      `json:"creditedMicrocredits,omitempty" gorm:"not null;default:0"`
	// RawResponse 只保存脱敏后的必要字段，便于对账，不保存密钥。
	RawResponse string `json:"-" gorm:"type:text"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (OpcpayPurchase) TableName() string { return "opcpay_purchases" }

type OpcpayConsumption struct {
	ID         string `json:"id" gorm:"primaryKey;size:36"`
	BusinessNo string `json:"businessNo" gorm:"size:80;uniqueIndex"`
	ActionID   string `json:"actionId" gorm:"size:80;index;uniqueIndex:idx_opcpay_consumption_user_action,priority:2"`
	UserID     string `json:"userId" gorm:"size:36;index;uniqueIndex:idx_opcpay_consumption_user_action,priority:1"`

	Amount       int    `json:"amount"`
	Reason       string `json:"reason" gorm:"size:200"`
	QuotaUnit    string `json:"quotaUnit" gorm:"size:12"`
	BusinessType string `json:"businessType,omitempty" gorm:"size:40;index"`
	BusinessID   string `json:"businessId,omitempty" gorm:"size:80;index"`

	Status         OpcpayConsumptionStatus `json:"status" gorm:"size:24;index"`
	Confirmed      bool                    `json:"confirmed" gorm:"not null;default:false"`
	ConsumeStatus  string                  `json:"consumeStatus" gorm:"size:32"`
	ConsumeOrderID string                  `json:"consumeOrderId" gorm:"size:120"`
	Remaining      *int                    `json:"remaining,omitempty"`
	Message        string                  `json:"message" gorm:"size:600"`
	ReasonCode     string                  `json:"reasonCode" gorm:"size:100"`
	LastError      string                  `json:"lastError" gorm:"size:600"`
	RawResponse    string                  `json:"-" gorm:"type:text"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (OpcpayConsumption) TableName() string { return "opcpay_consumptions" }
