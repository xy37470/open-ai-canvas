package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"yingce/backend/internal/model"
	"yingce/backend/internal/opcpay"

	"gorm.io/gorm"
)

// 一人付（opcpay）接入。这里只做三件事：
//   1. 只读展示服务能力与套餐（/capabilities、/product）；
//   2. 查询当前登录用户的权益，并在额度不足时给出支付宝购买入口；
//   3. 以“业务编号先落库”的方式发起购买/核销，超时和重启只恢复原编号。
// 支付成功只认上游 transactionQuery=PAID；页面回跳、二维码、READY 都不算付款事实。

var opcpayActionPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// 站内 1 积分 = 1,000,000 microcredits。一人付购买成功后按套餐积分数量同步到站内钱包。
const opcpayMicrocreditsPerPoint int64 = 1_000_000

// opcpayCreditSyncEnabled 默认把一人付付款同步为站内积分；设为 false 时才使用一人付原生额度核销。
func opcpayCreditSyncEnabled() bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv("opcpay_credit_sync")))
	return value == "" || value == "1" || value == "true" || value == "yes" || value == "all"
}

type OpcpayCapabilityView struct {
	PurchaseEntry        bool `json:"purchaseEntry"`
	EntitlementQuery     bool `json:"entitlementQuery"`
	Consumption          bool `json:"consumption"`
	PurchaseRequestQuery bool `json:"purchaseRequestQuery"`
	TransactionQuery     bool `json:"transactionQuery"`
	ConsumptionReversal  bool `json:"consumptionReversal"`
}

type OpcpayPlanView struct {
	SKUID           string `json:"skuId"`
	PlanID          string `json:"planId"`
	DisplayName     string `json:"displayName"`
	BillingMode     string `json:"billingMode"`
	Price           string `json:"price"`
	Currency        string `json:"currency"`
	PriceVersion    int64  `json:"priceVersion"`
	EntitlementRule string `json:"entitlementRule"`
	DurationPeriod  string `json:"durationPeriod,omitempty"`
	QuotaUnit       string `json:"quotaUnit,omitempty"`
	QuotaAmount     int    `json:"quotaAmount,omitempty"`
}

type OpcpayProductView struct {
	CapabilityStatus string           `json:"capabilityStatus"`
	ProductName      string           `json:"productName,omitempty"`
	ProductIconURL   string           `json:"productIconUrl,omitempty"`
	BillingMode      string           `json:"billingMode,omitempty"`
	QuotaUnit        string           `json:"quotaUnit,omitempty"`
	ReasonMessage    string           `json:"reasonMessage,omitempty"`
	Sellable         bool             `json:"sellable"`
	ChargingOptions  []OpcpayPlanView `json:"chargingOptions"`
}

type OpcpayAccessView struct {
	AccessGranted       bool   `json:"accessGranted"`
	RequiresConsumption bool   `json:"requiresConsumption"`
	Decision            string `json:"decision"`
	ReasonCode          string `json:"reasonCode,omitempty"`
	ValidFrom           string `json:"validFrom,omitempty"`
	ValidUntil          string `json:"validUntil,omitempty"`
	ProductName         string `json:"productName,omitempty"`
	PurchaseURL         string `json:"purchaseUrl,omitempty"`
	QuotaUnit           string `json:"quotaUnit,omitempty"`
	Total               *int   `json:"total,omitempty"`
	Used                *int   `json:"used,omitempty"`
	Remaining           *int   `json:"remaining,omitempty"`
	AsOfTime            string `json:"asOfTime,omitempty"`
}

type OpcpayPurchaseView struct {
	BusinessNo           string     `json:"businessNo"`
	ActionID             string     `json:"actionId"`
	SKUID                string     `json:"skuId"`
	PlanName             string     `json:"planName,omitempty"`
	Price                string     `json:"price,omitempty"`
	Currency             string     `json:"currency,omitempty"`
	Status               string     `json:"status"`
	PurchaseURL          string     `json:"purchaseUrl,omitempty"`
	PurchaseQRCode       string     `json:"purchaseQrCode,omitempty"`
	ExpireTime           string     `json:"expireTime,omitempty"`
	Confirmed            bool       `json:"confirmed"`
	QuotaAmount          int        `json:"quotaAmount,omitempty"`
	CreditedAt           *time.Time `json:"creditedAt,omitempty"`
	CreditedMicrocredits int64      `json:"creditedMicrocredits,omitempty"`
	Message              string     `json:"message,omitempty"`
	ReasonCode           string     `json:"reasonCode,omitempty"`
	TransactionStatus    string     `json:"transactionStatus,omitempty"`
	TransactionCheckedAt string     `json:"transactionCheckedAt,omitempty"`
	CreatedAt            time.Time  `json:"createdAt"`
	UpdatedAt            time.Time  `json:"updatedAt"`
}

type OpcpayConsumptionView struct {
	BusinessNo     string    `json:"businessNo"`
	ActionID       string    `json:"actionId"`
	Amount         int       `json:"amount"`
	Reason         string    `json:"reason"`
	QuotaUnit      string    `json:"quotaUnit,omitempty"`
	Status         string    `json:"status"`
	Confirmed      bool      `json:"confirmed"`
	ConsumeStatus  string    `json:"consumeStatus,omitempty"`
	ConsumeOrderID string    `json:"consumeOrderId,omitempty"`
	Remaining      *int      `json:"remaining,omitempty"`
	Message        string    `json:"message,omitempty"`
	ReasonCode     string    `json:"reasonCode,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

type OpcpayOverview struct {
	Configured   bool                    `json:"configured"`
	Message      string                  `json:"message,omitempty"`
	APIVersion   string                  `json:"apiVersion,omitempty"`
	Limitations  []string                `json:"limitations,omitempty"`
	Capabilities OpcpayCapabilityView    `json:"capabilities"`
	Product      *OpcpayProductView      `json:"product,omitempty"`
	Access       *OpcpayAccessView       `json:"access,omitempty"`
	Purchases    []OpcpayPurchaseView    `json:"purchases"`
	Consumptions []OpcpayConsumptionView `json:"consumptions"`
}

type OpcpayPurchaseRequest struct {
	ActionID string `json:"actionId"`
	SKUID    string `json:"skuId"`
}

type OpcpayConsumeRequest struct {
	ActionID     string `json:"actionId"`
	Amount       int    `json:"amount"`
	Reason       string `json:"reason"`
	BusinessType string `json:"businessType,omitempty"`
	BusinessID   string `json:"businessId,omitempty"`
}

// opcpayClientFactory 只在测试中替换，生产始终读服务端环境变量。
var opcpayClientFactory = func() (*opcpay.Client, error) {
	return opcpay.FromEnv()
}

func opcpayClient() (*opcpay.Client, error) {
	client, err := opcpayClientFactory()
	if errors.Is(err, opcpay.ErrNotConfigured) {
		return nil, nil
	}
	return client, err
}

// OpcpayOverview 汇总当前用户看到的套餐、权益和最近记录。
func (s *Service) OpcpayOverview(ctx context.Context, user *model.User) (*OpcpayOverview, error) {
	if user == nil {
		return nil, Unauthorized("请先登录")
	}
	// 支付确认可能发生在轮询之外；进入一人付面板时先把已付款未入账的订单补记到站内积分。
	if err := s.syncOpcpayCreditsForUser(ctx, user.ID); err != nil {
		log.Printf("opcpay credit sync failed: user=%s error=%v", user.ID, err)
	}
	client, err := opcpayClient()
	if err != nil {
		return nil, NewAppError(http.StatusInternalServerError, "一人付配置无效")
	}
	if client == nil {
		return &OpcpayOverview{
			Configured:   false,
			Message:      "服务端尚未配置一人付 API Key（环境变量 opcpay_api_key）",
			Purchases:    []OpcpayPurchaseView{},
			Consumptions: []OpcpayConsumptionView{},
		}, nil
	}
	capabilities, err := client.Capabilities(ctx)
	if err != nil {
		return nil, opcpayUpstreamError(err, "读取一人付服务能力失败")
	}
	overview := &OpcpayOverview{
		Configured:   true,
		APIVersion:   capabilities.APIVersion,
		Limitations:  capabilities.Limitations,
		Capabilities: opcpayCapabilitiesView(capabilities.Capabilities),
		Purchases:    []OpcpayPurchaseView{},
		Consumptions: []OpcpayConsumptionView{},
	}
	product, productErr := client.Product(ctx)
	if productErr != nil {
		overview.Message = "套餐信息暂时读取失败，请稍后刷新"
	} else {
		overview.Product = opcpayProductView(product, capabilities)
	}
	if capabilities.Capabilities.EntitlementQuery {
		access, accessErr := client.Access(ctx, user.ID, 1)
		if accessErr != nil {
			overview.Message = firstNonEmpty(overview.Message, "权益暂时读取失败，请稍后刷新")
		} else {
			overview.Access = opcpayAccessView(access)
		}
	}
	purchases, err := s.repo.RecentOpcpayPurchases(ctx, user.ID, 5)
	if err == nil {
		for index := range purchases {
			overview.Purchases = append(overview.Purchases, opcpayPurchaseView(&purchases[index]))
		}
	}
	consumptions, err := s.repo.RecentOpcpayConsumptions(ctx, user.ID, 5)
	if err == nil {
		for index := range consumptions {
			overview.Consumptions = append(overview.Consumptions, opcpayConsumptionView(&consumptions[index]))
		}
	}
	return overview, nil
}

// OpcpayCreatePurchase 发起一次购买。同一 actionId 重复调用只恢复原业务编号，不会新建订单。
func (s *Service) OpcpayCreatePurchase(ctx context.Context, user *model.User, req OpcpayPurchaseRequest) (*OpcpayPurchaseView, error) {
	if user == nil {
		return nil, Unauthorized("请先登录")
	}
	actionID := strings.TrimSpace(req.ActionID)
	if !opcpayActionPattern.MatchString(actionID) {
		return nil, BadAuthRequest("操作编号不合法，请刷新页面后重试")
	}
	client, err := opcpayClient()
	if err != nil {
		return nil, NewAppError(http.StatusInternalServerError, "一人付配置无效")
	}
	if client == nil {
		return nil, NewAppError(http.StatusServiceUnavailable, "服务端尚未配置一人付 API Key")
	}
	capabilities, err := client.Capabilities(ctx)
	if err != nil {
		return nil, opcpayUpstreamError(err, "读取一人付服务能力失败")
	}
	if !capabilities.ProviderConfigured || !capabilities.Capabilities.PurchaseEntry {
		return nil, NewAppError(http.StatusConflict, "当前商户尚未开通一人付购买入口")
	}
	product, err := client.Product(ctx)
	if err != nil {
		return nil, opcpayUpstreamError(err, "读取一人付套餐失败")
	}
	if product.CapabilityStatus != "ENABLED" {
		return nil, NewAppError(http.StatusConflict, opcpayProductUnavailableMessage(product))
	}
	plan, planErr := selectOpcpayPlan(product, req.SKUID)
	if planErr != nil {
		return nil, planErr
	}

	existing, loadErr := s.repo.OpcpayPurchaseByAction(ctx, user.ID, actionID)
	if loadErr != nil && !errors.Is(loadErr, gorm.ErrRecordNotFound) {
		return nil, loadErr
	}
	if existing != nil && existing.ID != "" {
		// 已有记录只做恢复：先查上游，必要时用同一业务编号和同一 SKU 重发。
		return s.recoverOpcpayPurchase(ctx, client, capabilities, product, existing)
	}

	record := &model.OpcpayPurchase{
		ID:          newID(),
		BusinessNo:  "opc" + newID(),
		ActionID:    actionID,
		UserID:      user.ID,
		SKUID:       plan.SKUID,
		PlanName:    plan.DisplayName,
		Price:       plan.Price,
		Currency:    plan.Currency,
		QuotaUnit:   plan.QuotaUnit,
		QuotaAmount: plan.QuotaAmount,
		Status:      model.OpcpayPurchaseCreated,
	}
	if err := s.repo.CreateOpcpayPurchase(ctx, record); err != nil {
		if !isOpcpayDuplicateKey(err) {
			return nil, err
		}
		record, err = s.repo.OpcpayPurchaseByAction(ctx, user.ID, actionID)
		if err != nil {
			return nil, err
		}
		return s.recoverOpcpayPurchase(ctx, client, capabilities, product, record)
	}
	return s.submitOpcpayPurchase(ctx, client, capabilities, record)
}

// OpcpayPurchaseStatus 用本地业务编号查询结果；只有 transactionQuery=PAID 才标记为已付款。
func (s *Service) OpcpayPurchaseStatus(ctx context.Context, user *model.User, businessNo string) (*OpcpayPurchaseView, error) {
	if user == nil {
		return nil, Unauthorized("请先登录")
	}
	record, err := s.repo.OpcpayPurchaseByBusinessNo(ctx, user.ID, strings.TrimSpace(businessNo))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, NotFound("购买记录不存在")
	}
	if err != nil {
		return nil, err
	}
	client, err := opcpayClient()
	if err != nil || client == nil {
		view := opcpayPurchaseView(record)
		return &view, nil
	}
	capabilities, err := client.Capabilities(ctx)
	if err != nil {
		view := opcpayPurchaseView(record)
		return &view, nil
	}
	return s.refreshOpcpayPurchase(ctx, client, capabilities, record)
}

// OpcpayConsume 正式核销次数/积分。只有上游 SUCCEEDED 且 confirmed=true 才算成功。
func (s *Service) OpcpayConsume(ctx context.Context, user *model.User, req OpcpayConsumeRequest) (*OpcpayConsumptionView, error) {
	if user == nil {
		return nil, Unauthorized("请先登录")
	}
	actionID := strings.TrimSpace(req.ActionID)
	if !opcpayActionPattern.MatchString(actionID) {
		return nil, BadAuthRequest("业务编号不合法")
	}
	if req.Amount <= 0 || req.Amount > 100 {
		return nil, BadAuthRequest("核销数量必须在 1 到 100 之间")
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || len([]rune(reason)) > 120 {
		return nil, BadAuthRequest("请填写 1 到 120 字的核销原因")
	}
	client, err := opcpayClient()
	if err != nil {
		return nil, NewAppError(http.StatusInternalServerError, "一人付配置无效")
	}
	if client == nil {
		return nil, NewAppError(http.StatusServiceUnavailable, "服务端尚未配置一人付 API Key")
	}
	capabilities, err := client.Capabilities(ctx)
	if err != nil {
		return nil, opcpayUpstreamError(err, "读取一人付服务能力失败")
	}
	if !capabilities.ProviderConfigured || !capabilities.Capabilities.Consumption {
		return nil, NewAppError(http.StatusConflict, "当前商户尚未开通一人付核销能力")
	}

	existing, loadErr := s.repo.OpcpayConsumptionByAction(ctx, user.ID, actionID)
	if loadErr != nil && !errors.Is(loadErr, gorm.ErrRecordNotFound) {
		return nil, loadErr
	}
	if existing != nil && existing.ID != "" {
		if existing.Status == model.OpcpayConsumptionSucceeded && existing.Confirmed {
			view := opcpayConsumptionView(existing)
			return &view, nil
		}
		return s.recoverOpcpayConsumption(ctx, client, existing)
	}

	record := &model.OpcpayConsumption{
		ID:           newID(),
		BusinessNo:   "opcc" + newID(),
		ActionID:     actionID,
		UserID:       user.ID,
		Amount:       req.Amount,
		Reason:       reason,
		BusinessType: strings.TrimSpace(req.BusinessType),
		BusinessID:   strings.TrimSpace(req.BusinessID),
		Status:       model.OpcpayConsumptionPending,
	}
	if err := s.repo.CreateOpcpayConsumption(ctx, record); err != nil {
		if !isOpcpayDuplicateKey(err) {
			return nil, err
		}
		record, err = s.repo.OpcpayConsumptionByAction(ctx, user.ID, actionID)
		if err != nil {
			return nil, err
		}
		return s.recoverOpcpayConsumption(ctx, client, record)
	}
	return s.submitOpcpayConsumption(ctx, client, record)
}

// OpcpayConsumptionStatus 用本地业务编号恢复核销结果。
func (s *Service) OpcpayConsumptionStatus(ctx context.Context, user *model.User, businessNo string) (*OpcpayConsumptionView, error) {
	if user == nil {
		return nil, Unauthorized("请先登录")
	}
	record, err := s.repo.OpcpayConsumptionByBusinessNo(ctx, user.ID, strings.TrimSpace(businessNo))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, NotFound("核销记录不存在")
	}
	if err != nil {
		return nil, err
	}
	client, err := opcpayClient()
	if err != nil || client == nil {
		view := opcpayConsumptionView(record)
		return &view, nil
	}
	return s.recoverOpcpayConsumption(ctx, client, record)
}

// OpcpayGateBusiness 是给业务侧调用的准入检查：先查权益，额度不足时返回可购买链接；
// 需要核销时用稳定的业务编号调用 OpcpayConsume（本函数不代替业务做核销）。
func (s *Service) OpcpayGateBusiness(ctx context.Context, user *model.User, amount int) (*OpcpayAccessView, error) {
	if user == nil {
		return nil, Unauthorized("请先登录")
	}
	client, err := opcpayClient()
	if err != nil {
		return nil, NewAppError(http.StatusServiceUnavailable, "读取一人付配置失败")
	}
	if client == nil {
		// 核销闸门一旦开启就必须失败关闭，不能因为漏配密钥而放行。
		return nil, NewAppError(http.StatusServiceUnavailable, "一人付核销已开启，但服务端尚未配置 API Key")
	}
	capabilities, err := client.Capabilities(ctx)
	if err != nil {
		return nil, opcpayUpstreamError(err, "读取一人付服务能力失败")
	}
	if !capabilities.Capabilities.EntitlementQuery {
		return nil, NewAppError(http.StatusServiceUnavailable, "一人付当前未开放权益查询，无法执行按次核销")
	}
	access, err := client.Access(ctx, user.ID, amount)
	if err != nil {
		return nil, opcpayUpstreamError(err, "查询一人付权益失败")
	}
	view := opcpayAccessView(access)
	if !access.AccessGranted {
		appErr := NewAppError(http.StatusPaymentRequired, "一人付额度不足，请在「积分中心 → 一人付」购买套餐")
		appErr.Details = map[string]any{
			"decision":    view.Decision,
			"purchaseUrl": view.PurchaseURL,
			"remaining":   view.Remaining,
		}
		return view, appErr
	}
	return view, nil
}

// OpcpayTaskGate 把一人付接到生成任务入口。默认关闭，只有设置 opcpay_gate=video/image/all
// 才生效；未开启时完全不改变现有计费。启用后先查权益，再按任务幂等键核销。
func (s *Service) OpcpayTaskGate(ctx context.Context, user *model.User, taskType string, idempotencyKey string) error {
	// 开启站内积分同步时，一人付只作为收款通道，任务继续走站内积分计费，避免同一笔购买被双重扣减。
	if opcpayCreditSyncEnabled() {
		return nil
	}
	gate := strings.ToLower(strings.TrimSpace(os.Getenv("opcpay_gate")))
	if gate == "" {
		return nil
	}
	capability := opcpayTaskCapability(taskType)
	if capability == "" {
		return nil
	}
	enabled := false
	for _, item := range strings.Split(gate, ",") {
		item = strings.TrimSpace(item)
		if item == "all" || item == capability {
			enabled = true
			break
		}
	}
	if !enabled {
		return nil
	}
	amount := 1
	if raw := strings.TrimSpace(os.Getenv("opcpay_gate_amount")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 100 {
			amount = parsed
		}
	}
	access, err := s.OpcpayGateBusiness(ctx, user, amount)
	if err != nil {
		return err
	}
	if access == nil || !access.RequiresConsumption {
		return nil
	}
	actionID := "task-" + strings.TrimSpace(idempotencyKey)
	if !opcpayActionPattern.MatchString(actionID) {
		return NewAppError(http.StatusBadRequest, "任务缺少稳定的幂等编号，无法核销一人付额度")
	}
	consumption, consumeErr := s.OpcpayConsume(ctx, user, OpcpayConsumeRequest{
		ActionID:     actionID,
		Amount:       amount,
		Reason:       "生成任务 " + capability,
		BusinessType: capability,
		BusinessID:   strings.TrimSpace(idempotencyKey),
	})
	if consumeErr != nil {
		return consumeErr
	}
	if consumption.Status != string(model.OpcpayConsumptionSucceeded) || !consumption.Confirmed {
		appErr := NewAppError(http.StatusConflict, "一人付额度核销尚未确认，请稍后重试")
		appErr.Details = map[string]any{"businessNo": consumption.BusinessNo, "status": consumption.Status}
		return appErr
	}
	return nil
}

func (s *Service) submitOpcpayPurchase(ctx context.Context, client *opcpay.Client, capabilities *opcpay.Capabilities, record *model.OpcpayPurchase) (*OpcpayPurchaseView, error) {
	purchase, err := client.Purchase(ctx, opcpay.PurchaseRequest{
		UserID:         record.UserID,
		IdempotencyKey: record.BusinessNo,
		SKUID:          record.SKUID,
		CallbackURL:    opcpayCallbackURL(),
	})
	if err != nil {
		// 网络超时/5xx/限流都可能是“已受理但结果未知”，保留原编号等待查询。
		var apiErr *opcpay.APIError
		if errors.As(err, &apiErr) && !apiErr.Retryable && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 {
			record.Status = model.OpcpayPurchaseFailed
			record.Message = apiErr.Error()
			record.ReasonCode = apiErr.Code
			record.LastError = apiErr.Message
		} else {
			record.Status = model.OpcpayPurchaseUnknown
			record.Message = "购买请求结果待确认，请稍后刷新"
			record.LastError = err.Error()
		}
		_ = s.repo.SaveOpcpayPurchase(ctx, record)
		view := opcpayPurchaseView(record)
		return &view, nil
	}
	s.applyOpcpayPurchase(record, purchase)
	if record.Status == model.OpcpayPurchaseReady && capabilities.Capabilities.TransactionQuery {
		// READY 只是拿到了支付链接，不检查一次支付状态也不代表已付款；这里仅预取状态，不改变 READY 语义。
		if status, err := client.TransactionQuery(ctx, record.UserID, record.BusinessNo); err == nil {
			applyOpcpayTransaction(record, status)
		}
	}
	if err := s.repo.SaveOpcpayPurchase(ctx, record); err != nil {
		return nil, err
	}
	view := opcpayPurchaseView(record)
	return &view, nil
}

func (s *Service) recoverOpcpayPurchase(ctx context.Context, client *opcpay.Client, capabilities *opcpay.Capabilities, product *opcpay.Product, record *model.OpcpayPurchase) (*OpcpayPurchaseView, error) {
	view, err := s.refreshOpcpayPurchase(ctx, client, capabilities, record)
	if err != nil {
		return nil, err
	}
	if view.PurchaseURL != "" || view.Status == string(model.OpcpayPurchaseFailed) {
		return view, nil
	}
	// 上游没有返回可用链接时，用同一业务编号和同一 SKU 重发；参数必须与首次一致。
	if product != nil {
		if plan, planErr := selectOpcpayPlan(product, record.SKUID); planErr == nil {
			record.SKUID = plan.SKUID
			record.PlanName = plan.DisplayName
			record.Price = plan.Price
			record.Currency = plan.Currency
			record.QuotaUnit = plan.QuotaUnit
		}
	}
	return s.submitOpcpayPurchase(ctx, client, capabilities, record)
}

func (s *Service) refreshOpcpayPurchase(ctx context.Context, client *opcpay.Client, capabilities *opcpay.Capabilities, record *model.OpcpayPurchase) (*OpcpayPurchaseView, error) {
	if capabilities.Capabilities.PurchaseRequestQuery {
		if result, err := client.PurchaseQuery(ctx, record.UserID, record.BusinessNo); err == nil && result != nil {
			applyOpcpayPurchaseRecord(record, result)
		}
	}
	if capabilities.Capabilities.TransactionQuery {
		if status, err := client.TransactionQuery(ctx, record.UserID, record.BusinessNo); err == nil && status != nil {
			applyOpcpayTransaction(record, status)
		}
	}
	// PAID 是唯一入账依据；入账本身按业务编号幂等，重复查询不会重复加积分。
	if err := s.syncOpcpayPurchaseCredits(ctx, record); err != nil {
		record.LastError = err.Error()
		log.Printf("opcpay credit sync failed: business=%s user=%s error=%v", record.BusinessNo, record.UserID, err)
	}
	if err := s.repo.SaveOpcpayPurchase(ctx, record); err != nil {
		return nil, err
	}
	view := opcpayPurchaseView(record)
	return &view, nil
}

// SyncOpcpayCredits 在启动或维护时补记所有已付款未入账的一人付购买。
func (s *Service) SyncOpcpayCredits(ctx context.Context) error {
	return s.syncOpcpayCreditsForUser(ctx, "")
}

// syncOpcpayCreditsForUser 补记当前用户所有已付款但未同步的购买。
func (s *Service) syncOpcpayCreditsForUser(ctx context.Context, userID string) error {
	items, err := s.repo.UncreditedPaidOpcpayPurchases(ctx, userID)
	if err != nil {
		return err
	}
	var firstErr error
	for index := range items {
		if err := s.syncOpcpayPurchaseCredits(ctx, &items[index]); err != nil {
			items[index].LastError = err.Error()
			if firstErr == nil {
				firstErr = err
			}
		}
		// 成功时也要保存 credited_at/quota_amount；失败时保存错误，方便下次重试。
		if err := s.repo.SaveOpcpayPurchase(ctx, &items[index]); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// syncOpcpayPurchaseCredits 把一笔已确认付款的一人付积分包同步到站内积分。
// 只处理 POINT 套餐；同一业务编号通过 credit_ledger_entries.reference_key 保证只入账一次。
func (s *Service) syncOpcpayPurchaseCredits(ctx context.Context, record *model.OpcpayPurchase) error {
	if record == nil || !record.Confirmed || record.TransactionStatus != "PAID" || record.CreditedAt != nil {
		return nil
	}
	if !opcpayCreditSyncEnabled() {
		return nil
	}
	if record.QuotaUnit != "POINT" {
		// 当前站内只有积分账本；次数包不在这里换算，避免把“次”误当“积分”。
		return nil
	}
	quotaAmount := record.QuotaAmount
	if quotaAmount <= 0 {
		quotaAmount = opcpayQuotaAmountFromRaw(record.RawResponse)
		if quotaAmount > 0 {
			record.QuotaAmount = quotaAmount
		}
	}
	if quotaAmount <= 0 {
		return fmt.Errorf("一人付购买 %s 缺少套餐积分数量，无法同步站内积分", record.BusinessNo)
	}
	microcredits := int64(quotaAmount) * opcpayMicrocreditsPerPoint
	note := fmt.Sprintf("一人付购买 %s（%d 积分）", strings.TrimSpace(record.PlanName), quotaAmount)
	if _, _, err := s.repo.GrantCreditsOnce(record.UserID, model.CreditLedgerPaymentTopup, microcredits, "opcpay:"+record.BusinessNo, note); err != nil {
		return err
	}
	now := time.Now()
	record.CreditedAt = &now
	record.CreditedMicrocredits = microcredits
	record.LastError = ""
	return nil
}

// opcpayQuotaAmountFromRaw 兼容 113 迁移前的历史记录：从已脱敏的原始响应里补出套餐积分数量。
func opcpayQuotaAmountFromRaw(raw string) int {
	var payload struct {
		QuotaAmount    int                    `json:"quota_amount"`
		ChargingOption *opcpay.ChargingOption `json:"charging_option"`
		Response       *struct {
			ChargingOption *opcpay.ChargingOption `json:"charging_option"`
		} `json:"response"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return 0
	}
	if payload.QuotaAmount > 0 {
		return payload.QuotaAmount
	}
	if payload.ChargingOption != nil && payload.ChargingOption.QuotaAmount > 0 {
		return payload.ChargingOption.QuotaAmount
	}
	if payload.Response != nil && payload.Response.ChargingOption != nil {
		return payload.Response.ChargingOption.QuotaAmount
	}
	return 0
}

func (s *Service) submitOpcpayConsumption(ctx context.Context, client *opcpay.Client, record *model.OpcpayConsumption) (*OpcpayConsumptionView, error) {
	result, err := client.Consume(ctx, opcpay.ConsumeRequest{
		UserID:         record.UserID,
		IdempotencyKey: record.BusinessNo,
		Amount:         record.Amount,
		Reason:         record.Reason,
	})
	if err != nil {
		var apiErr *opcpay.APIError
		if errors.As(err, &apiErr) && !apiErr.Retryable && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 {
			record.Status = model.OpcpayConsumptionFailed
			record.Message = apiErr.Error()
			record.ReasonCode = apiErr.Code
			record.LastError = apiErr.Message
		} else {
			record.Status = model.OpcpayConsumptionUnknown
			record.Message = "核销结果待确认，请稍后刷新"
			record.LastError = err.Error()
		}
		_ = s.repo.SaveOpcpayConsumption(ctx, record)
		view := opcpayConsumptionView(record)
		return &view, nil
	}
	applyOpcpayConsumption(record, result)
	if err := s.repo.SaveOpcpayConsumption(ctx, record); err != nil {
		return nil, err
	}
	view := opcpayConsumptionView(record)
	return &view, nil
}

func (s *Service) recoverOpcpayConsumption(ctx context.Context, client *opcpay.Client, record *model.OpcpayConsumption) (*OpcpayConsumptionView, error) {
	// 先按原编号查询，确认是否已经成功；查询不到再重发同一编号。
	if result, err := client.Consumption(ctx, record.UserID, record.BusinessNo); err == nil && result != nil {
		applyOpcpayConsumption(record, result)
		if err := s.repo.SaveOpcpayConsumption(ctx, record); err != nil {
			return nil, err
		}
		if record.Status == model.OpcpayConsumptionSucceeded && record.Confirmed {
			view := opcpayConsumptionView(record)
			return &view, nil
		}
	}
	return s.submitOpcpayConsumption(ctx, client, record)
}

func (s *Service) applyOpcpayPurchase(record *model.OpcpayPurchase, purchase *opcpay.Purchase) {
	if record == nil || purchase == nil {
		return
	}
	switch purchase.Status {
	case "READY":
		record.Status = model.OpcpayPurchaseReady
	case "FAILED":
		record.Status = model.OpcpayPurchaseFailed
	default:
		record.Status = model.OpcpayPurchaseUnknown
	}
	record.PurchaseURL = purchase.PurchaseURL
	record.PurchaseQRCode = purchase.PurchaseQRCode
	record.ExpireTime = purchase.ExpireTime
	record.Confirmed = purchase.Confirmed
	record.Message = purchase.Message
	record.ReasonCode = purchase.ReasonCode
	if purchase.ChargingOption != nil {
		record.SKUID = purchase.ChargingOption.SKUID
		record.PlanName = purchase.ChargingOption.DisplayName
		record.Price = purchase.ChargingOption.Price
		record.Currency = purchase.ChargingOption.Currency
		record.QuotaUnit = purchase.ChargingOption.QuotaUnit
		record.QuotaAmount = purchase.ChargingOption.QuotaAmount
	}
	record.RawResponse = opcpayJSON(purchase)
}

func applyOpcpayPurchaseRecord(record *model.OpcpayPurchase, result *opcpay.PurchaseRecord) {
	if record == nil || result == nil {
		return
	}
	record.UpstreamStatus = result.Status
	if result.Response != nil {
		// 查询结果里的 response 才是最新可用的支付链接；不能用本地过期快照覆盖。
		if result.Response.PurchaseURL != "" {
			record.PurchaseURL = result.Response.PurchaseURL
		}
		if result.Response.PurchaseQRCode != "" {
			record.PurchaseQRCode = result.Response.PurchaseQRCode
		}
		if result.Response.ExpireTime != "" {
			record.ExpireTime = result.Response.ExpireTime
		}
		if result.Response.Message != "" {
			record.Message = result.Response.Message
		}
		if result.Response.ReasonCode != "" {
			record.ReasonCode = result.Response.ReasonCode
		}
		if result.Response.ChargingOption != nil {
			record.QuotaUnit = firstNonEmpty(record.QuotaUnit, result.Response.ChargingOption.QuotaUnit)
			if result.Response.ChargingOption.QuotaAmount > 0 {
				record.QuotaAmount = result.Response.ChargingOption.QuotaAmount
			}
		}
		record.Confirmed = record.Confirmed || result.Response.Confirmed
	}
	switch result.Status {
	case "READY":
		if record.Status != model.OpcpayPurchaseReady {
			record.Status = model.OpcpayPurchaseReady
		}
	case "FAILED":
		record.Status = model.OpcpayPurchaseFailed
	}
	record.RawResponse = opcpayJSON(result)
}

func applyOpcpayTransaction(record *model.OpcpayPurchase, status *opcpay.TransactionStatus) {
	if record == nil || status == nil {
		return
	}
	record.TransactionStatus = status.Status
	if status.CheckedAt != nil {
		record.TransactionCheckedAt = *status.CheckedAt
	}
	if status.Status == "PAID" {
		// 只有经过上游验签的 PAID 才作为付款事实。
		record.Confirmed = true
	}
}

func applyOpcpayConsumption(record *model.OpcpayConsumption, result *opcpay.Consumption) {
	if record == nil || result == nil {
		return
	}
	switch result.Status {
	case "SUCCEEDED":
		record.Status = model.OpcpayConsumptionSucceeded
	case "PROCESSING":
		record.Status = model.OpcpayConsumptionProcessing
	case "FAILED":
		record.Status = model.OpcpayConsumptionFailed
	default:
		record.Status = model.OpcpayConsumptionUnknown
	}
	// 只有同时满足 SUCCEEDED 与 confirmed=true 才能进入“已核销”。
	if record.Status == model.OpcpayConsumptionSucceeded && !result.Confirmed {
		record.Status = model.OpcpayConsumptionProcessing
	}
	record.Confirmed = result.Status == "SUCCEEDED" && result.Confirmed
	record.ConsumeStatus = result.ConsumeStatus
	record.ConsumeOrderID = result.ConsumeOrderID
	record.Remaining = result.Remaining
	record.Message = result.Message
	record.ReasonCode = result.ReasonCode
	record.RawResponse = opcpayJSON(result)
}

func opcpayCapabilitiesView(flags opcpay.CapabilityFlags) OpcpayCapabilityView {
	return OpcpayCapabilityView{
		PurchaseEntry:        flags.PurchaseEntry,
		EntitlementQuery:     flags.EntitlementQuery,
		Consumption:          flags.Consumption,
		PurchaseRequestQuery: flags.PurchaseRequestQuery,
		TransactionQuery:     flags.TransactionQuery,
		ConsumptionReversal:  flags.ConsumptionReversal,
	}
}

func opcpayProductView(product *opcpay.Product, capabilities *opcpay.Capabilities) *OpcpayProductView {
	if product == nil {
		return nil
	}
	view := &OpcpayProductView{
		CapabilityStatus: product.CapabilityStatus,
		ProductName:      product.ProductName,
		ProductIconURL:   product.ProductIconURL,
		BillingMode:      product.BillingMode,
		QuotaUnit:        product.QuotaUnit,
		ReasonMessage:    product.ReasonMessage,
		ChargingOptions:  make([]OpcpayPlanView, 0, len(product.ChargingOptions)),
	}
	for _, option := range product.ChargingOptions {
		view.ChargingOptions = append(view.ChargingOptions, OpcpayPlanView{
			SKUID:           option.SKUID,
			PlanID:          option.PlanID,
			DisplayName:     option.DisplayName,
			BillingMode:     option.BillingMode,
			Price:           option.Price,
			Currency:        option.Currency,
			PriceVersion:    option.PriceVersion,
			EntitlementRule: option.EntitlementRule,
			DurationPeriod:  option.DurationPeriod,
			QuotaUnit:       option.QuotaUnit,
			QuotaAmount:     option.QuotaAmount,
		})
	}
	view.Sellable = capabilities != nil && capabilities.ProviderConfigured &&
		capabilities.Capabilities.PurchaseEntry && product.CapabilityStatus == "ENABLED" && len(product.ChargingOptions) > 0
	return view
}

func opcpayAccessView(access *opcpay.Access) *OpcpayAccessView {
	if access == nil {
		return nil
	}
	decision := access.Decision
	if decision == "" {
		if access.AccessGranted {
			decision = "ALLOW"
		} else {
			decision = "PURCHASE_REQUIRED"
		}
	}
	return &OpcpayAccessView{
		AccessGranted:       access.AccessGranted,
		RequiresConsumption: access.RequiresConsumption,
		Decision:            decision,
		ReasonCode:          access.ReasonCode,
		ValidFrom:           access.ValidFrom,
		ValidUntil:          access.ValidUntil,
		ProductName:         access.ProductName,
		PurchaseURL:         access.PurchaseURL,
		QuotaUnit:           access.QuotaUnit,
		Total:               access.Total,
		Used:                access.Used,
		Remaining:           access.Remaining,
		AsOfTime:            access.AsOfTime,
	}
}

func opcpayPurchaseView(record *model.OpcpayPurchase) OpcpayPurchaseView {
	return OpcpayPurchaseView{
		BusinessNo:           record.BusinessNo,
		ActionID:             record.ActionID,
		SKUID:                record.SKUID,
		PlanName:             record.PlanName,
		Price:                record.Price,
		Currency:             record.Currency,
		Status:               string(record.Status),
		PurchaseURL:          record.PurchaseURL,
		PurchaseQRCode:       record.PurchaseQRCode,
		ExpireTime:           record.ExpireTime,
		Confirmed:            record.Confirmed,
		QuotaAmount:          record.QuotaAmount,
		CreditedAt:           record.CreditedAt,
		CreditedMicrocredits: record.CreditedMicrocredits,
		Message:              record.Message,
		ReasonCode:           record.ReasonCode,
		TransactionStatus:    record.TransactionStatus,
		TransactionCheckedAt: record.TransactionCheckedAt,
		CreatedAt:            record.CreatedAt,
		UpdatedAt:            record.UpdatedAt,
	}
}

func opcpayConsumptionView(record *model.OpcpayConsumption) OpcpayConsumptionView {
	return OpcpayConsumptionView{
		BusinessNo:     record.BusinessNo,
		ActionID:       record.ActionID,
		Amount:         record.Amount,
		Reason:         record.Reason,
		QuotaUnit:      record.QuotaUnit,
		Status:         string(record.Status),
		Confirmed:      record.Confirmed,
		ConsumeStatus:  record.ConsumeStatus,
		ConsumeOrderID: record.ConsumeOrderID,
		Remaining:      record.Remaining,
		Message:        record.Message,
		ReasonCode:     record.ReasonCode,
		CreatedAt:      record.CreatedAt,
		UpdatedAt:      record.UpdatedAt,
	}
}

func selectOpcpayPlan(product *opcpay.Product, skuID string) (*opcpay.ChargingOption, error) {
	if product == nil {
		return nil, NewAppError(http.StatusConflict, "一人付套餐信息不可用")
	}
	skuID = strings.TrimSpace(skuID)
	if skuID == "" {
		if len(product.ChargingOptions) == 1 {
			return &product.ChargingOptions[0], nil
		}
		return nil, BadAuthRequest("请选择一个套餐")
	}
	for index := range product.ChargingOptions {
		if product.ChargingOptions[index].SKUID == skuID {
			return &product.ChargingOptions[index], nil
		}
	}
	return nil, BadAuthRequest("套餐已更新，请刷新后重新选择")
}

func opcpayProductUnavailableMessage(product *opcpay.Product) string {
	if product != nil && strings.TrimSpace(product.ReasonMessage) != "" {
		return product.ReasonMessage
	}
	if product == nil {
		return "一人付套餐未配置"
	}
	switch product.CapabilityStatus {
	case "NOT_CONFIGURED":
		return "一人付商户尚未配置商品"
	case "CONFIGURING":
		return "一人付商品正在配置中"
	case "PENDING":
		return "一人付商品正在审核中"
	case "ACTION_REQUIRED":
		return "一人付商品需要商户处理后才可售卖"
	case "DISABLED":
		return "一人付商品已停用"
	case "TERMINATED":
		return "一人付商品已终止"
	default:
		return "一人付商品当前不可购买"
	}
}

func opcpayTaskCapability(taskType string) string {
	taskType = strings.ToLower(strings.TrimSpace(taskType))
	switch {
	case strings.Contains(taskType, "video"):
		return "video"
	case strings.Contains(taskType, "image"):
		return "image"
	case strings.Contains(taskType, "audio") || strings.Contains(taskType, "voice"):
		return "audio"
	case strings.Contains(taskType, "text"):
		return "text"
	default:
		return ""
	}
}

func opcpayCallbackURL() string {
	value := strings.TrimSpace(os.Getenv("opcpay_return_url"))
	if value == "" {
		return ""
	}
	// 只接受 HTTPS，避免把用户带到任意 http 地址。
	if !strings.HasPrefix(strings.ToLower(value), "https://") {
		return ""
	}
	return value
}

func opcpayUpstreamError(err error, fallback string) *AppError {
	var apiErr *opcpay.APIError
	if errors.As(err, &apiErr) {
		message := firstNonEmpty(apiErr.Message, fallback)
		if apiErr.IsAuthError() {
			message = "一人付鉴权失败，请管理员检查服务端 API Key"
		}
		appErr := NewAppError(http.StatusBadGateway, message)
		appErr.Details = map[string]any{"requestId": apiErr.RequestID, "errorCode": apiErr.Code, "retryable": apiErr.Retryable}
		return appErr
	}
	return NewAppError(http.StatusBadGateway, fallback)
}

func isOpcpayDuplicateKey(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unique constraint") || strings.Contains(message, "duplicate key") || strings.Contains(message, "unique failed")
}

func opcpayJSON(value any) string {
	payload, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	if len(payload) > 16<<10 {
		return ""
	}
	return string(payload)
}
