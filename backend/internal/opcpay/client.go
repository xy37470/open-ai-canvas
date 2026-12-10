// Package opcpay 是「一人付」服务端的只读/交易客户端。
//
// 设计约束：
//   - API Key 只从服务端环境变量 opcpay_api_key 读取，不落库、不进前端、不写日志。
//   - Base URL 必须是 HTTPS，默认 https://ai6666.com/opcpay/api/pay/v1。
//   - 超时、限流和 5xx 一律视为“结果未知”，由调用方用同一业务编号恢复，绝不换号重试。
//   - 页面跳转、二维码出现都不代表已付款；只有 transactionQuery 返回 PAID 才算付款事实。
package opcpay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	// DefaultBaseURL 是官方生产入口。
	DefaultBaseURL = "https://ai6666.com/opcpay/api/pay/v1"
	// APIKeyEnv 是一人付 API Key 的唯一来源。
	APIKeyEnv = "opcpay_api_key"
	// BaseURLEnv 允许私有化部署覆盖入口；仍强制 HTTPS。
	BaseURLEnv = "opcpay_base_url"

	maxResponseBytes = 4 << 20
)

// ErrNotConfigured 表示服务端没有注入 API Key。界面应显示“未配置”，而不是报密钥错误。
var ErrNotConfigured = errors.New("服务端未配置一人付 API Key（环境变量 opcpay_api_key）")

// APIError 是上游返回的结构化错误。Message 可安全展示，Body 不包含密钥。
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RequestID  string
	Retryable  bool
	Body       map[string]any
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	message := strings.TrimSpace(e.Message)
	if message == "" {
		message = "一人付接口请求失败"
	}
	if e.Code != "" {
		return fmt.Sprintf("%s（%s）", message, e.Code)
	}
	return message
}

// IsNotFound 判断上游是否明确表示资源不存在。
func (e *APIError) IsNotFound() bool { return e != nil && e.StatusCode == http.StatusNotFound }

// IsAuthError 判断是否是 Key 无效/无权限。与“余额不足”严格区分。
func (e *APIError) IsAuthError() bool {
	return e != nil && (e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden)
}

// Client 是并发安全的。
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// Config 是构造客户端的显式配置。
type Config struct {
	APIKey  string
	BaseURL string
	// HTTPClient 仅用于测试注入受信任的测试证书客户端；生产留空使用内置超时客户端。
	HTTPClient *http.Client
}

// FromEnv 读取服务端环境变量。Key 为空时返回 ErrNotConfigured，调用方据此降级展示。
func FromEnv() (*Client, error) {
	return New(Config{APIKey: strings.TrimSpace(os.Getenv(APIKeyEnv)), BaseURL: strings.TrimSpace(os.Getenv(BaseURLEnv))})
}

// New 校验并构造客户端。
func New(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, ErrNotConfigured
	}
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errors.New("一人付接口地址必须使用 HTTPS")
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				// 禁止把 Authorization 带到重定向目标。
				return http.ErrUseLastResponse
			},
		}
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  strings.TrimSpace(cfg.APIKey),
		http:    httpClient,
	}, nil
}

// CapabilityFlags 对应 /capabilities 的 capabilities 字段。
type CapabilityFlags struct {
	PurchaseEntry        bool `json:"purchase_entry"`
	EntitlementQuery     bool `json:"entitlement_query"`
	Consumption          bool `json:"consumption"`
	PurchaseRequestQuery bool `json:"purchase_request_query"`
	PurchaseRequestList  bool `json:"purchase_request_list"`
	ConsumptionList      bool `json:"consumption_list"`
	Webhooks             bool `json:"webhooks"`
	EntitlementMonitor   bool `json:"entitlement_monitoring"`
	TransactionQuery     bool `json:"transaction_query"`
	TransactionList      bool `json:"transaction_list"`
	Refund               bool `json:"refund"`
	RefundQuery          bool `json:"refund_query"`
	Bills                bool `json:"bills"`
	AutomaticRenewal     bool `json:"automatic_renewal"`
	ConsumptionReversal  bool `json:"consumption_reversal"`
}

// Capabilities 对应 /capabilities。
type Capabilities struct {
	APIVersion         string          `json:"api_version"`
	ProviderConfigured bool            `json:"provider_configured"`
	Capabilities       CapabilityFlags `json:"capabilities"`
	WebhookEvents      []string        `json:"webhook_events"`
	Limitations        []string        `json:"limitations"`
}

// ChargingOption 是上游定价套餐。价格以字符串传输，避免浮点误差。
type ChargingOption struct {
	SKUID           string `json:"sku_id"`
	PlanID          string `json:"plan_id"`
	DisplayName     string `json:"display_name"`
	BillingMode     string `json:"billing_mode"`
	Price           string `json:"price"`
	Currency        string `json:"currency"`
	PriceVersion    int64  `json:"price_version"`
	EntitlementRule string `json:"entitlement_rule"`
	DurationPeriod  string `json:"duration_period,omitempty"`
	QuotaUnit       string `json:"quota_unit,omitempty"`
	QuotaAmount     int    `json:"quota_amount,omitempty"`
}

// Product 对应 /product。
type Product struct {
	CapabilityStatus string           `json:"capability_status"`
	ProductName      string           `json:"product_name,omitempty"`
	ProductIconURL   string           `json:"product_icon_url,omitempty"`
	StatusVersion    any              `json:"status_version,omitempty"`
	BillingMode      string           `json:"billing_mode,omitempty"`
	QuotaUnit        string           `json:"quota_unit,omitempty"`
	ChargingOptions  []ChargingOption `json:"charging_options"`
	ReasonMessage    string           `json:"reason_message,omitempty"`
}

// Access 对应 /access。remaining 只在配额型套餐下有意义。
type Access struct {
	AccessGranted       bool             `json:"access_granted"`
	RequiresConsumption bool             `json:"requires_consumption,omitempty"`
	Decision            string           `json:"decision,omitempty"`
	ReasonCode          string           `json:"reason_code,omitempty"`
	ValidFrom           string           `json:"valid_from,omitempty"`
	ValidUntil          string           `json:"valid_until,omitempty"`
	ProductName         string           `json:"product_name,omitempty"`
	ProductIconURL      string           `json:"product_icon_url,omitempty"`
	CapabilityStatus    string           `json:"capability_status,omitempty"`
	PurchaseURL         string           `json:"purchase_url,omitempty"`
	PurchaseQRCode      string           `json:"purchase_qr_code,omitempty"`
	ChargingOptions     []ChargingOption `json:"charging_options,omitempty"`
	QuotaUnit           string           `json:"quota_unit,omitempty"`
	Total               *int             `json:"total,omitempty"`
	Used                *int             `json:"used,omitempty"`
	Remaining           *int             `json:"remaining,omitempty"`
	AsOfTime            string           `json:"as_of_time,omitempty"`
}

// PurchaseRequest 是 POST /purchase 的请求体。
type PurchaseRequest struct {
	UserID         string `json:"user_id"`
	IdempotencyKey string `json:"idempotency_key"`
	SKUID          string `json:"sku_id,omitempty"`
	CallbackURL    string `json:"callback_url,omitempty"`
}

// Purchase 是 POST /purchase 的响应。
type Purchase struct {
	Status         string          `json:"status"`
	IdempotencyKey string          `json:"idempotency_key"`
	PurchaseURL    string          `json:"purchase_url,omitempty"`
	PurchaseQRCode string          `json:"purchase_qr_code,omitempty"`
	ExpireTime     string          `json:"expire_time,omitempty"`
	ChargingOption *ChargingOption `json:"charging_option,omitempty"`
	Confirmed      bool            `json:"confirmed,omitempty"`
	Message        string          `json:"message,omitempty"`
	ReasonCode     string          `json:"reason_code,omitempty"`
	Consumed       *int            `json:"consumed,omitempty"`
}

// PurchaseRecord 是 GET /purchase/query 的响应（上游 PayRecord）。
type PurchaseRecord struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind"`
	IdempotencyKey string    `json:"idempotency_key"`
	Status         string    `json:"status"`
	UserID         string    `json:"user_id"`
	SKUID          *string   `json:"sku_id"`
	Amount         *string   `json:"amount"`
	Reason         *string   `json:"reason"`
	Response       *Purchase `json:"response"`
	ExpiresAt      *string   `json:"expires_at"`
	CreatedAt      string    `json:"created_at"`
	UpdatedAt      string    `json:"updated_at"`
}

// ConsumeRequest 是 POST /consume 的请求体。
type ConsumeRequest struct {
	UserID         string `json:"user_id"`
	IdempotencyKey string `json:"idempotency_key"`
	Amount         int    `json:"amount"`
	Reason         string `json:"reason"`
}

// Consumption 是 POST /consume 与 GET /consumption 的响应。
type Consumption struct {
	Status         string `json:"status"`
	Confirmed      bool   `json:"confirmed"`
	IdempotencyKey string `json:"idempotency_key"`
	ConsumeStatus  string `json:"consume_status,omitempty"`
	ConsumeOrderID string `json:"consume_order_id,omitempty"`
	ConsumeReason  string `json:"consume_reason,omitempty"`
	QuotaUnit      string `json:"quota_unit,omitempty"`
	Consumed       *int   `json:"consumed,omitempty"`
	Remaining      *int   `json:"remaining,omitempty"`
	ReasonCode     string `json:"reason_code,omitempty"`
	UpdateTime     string `json:"update_time,omitempty"`
	Message        string `json:"message,omitempty"`
}

// TransactionStatus 是 POST /transactions/query 的响应。checked_at 是上游验签时间，可能为空或滞后。
type TransactionStatus struct {
	ProjectID      string  `json:"project_id"`
	UserID         string  `json:"user_id"`
	IdempotencyKey string  `json:"idempotency_key"`
	Status         string  `json:"status"`
	TradeNo        *string `json:"trade_no"`
	CheckedAt      *string `json:"checked_at"`
	StatusSource   *string `json:"status_source"`
	CreatedAt      string  `json:"created_at"`
	FetchedAt      string  `json:"fetched_at"`
}

// Capabilities 只读查询服务能力。
func (c *Client) Capabilities(ctx context.Context) (*Capabilities, error) {
	var result Capabilities
	if err := c.request(ctx, http.MethodGet, "/capabilities", nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Product 只读查询商户套餐与上架状态。
func (c *Client) Product(ctx context.Context) (*Product, error) {
	var result Product
	if err := c.request(ctx, http.MethodGet, "/product", nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Access 查询权益。amount 表示本次业务预计要消耗的额度，用于判断是否足够。
func (c *Client) Access(ctx context.Context, userID string, amount int) (*Access, error) {
	if amount <= 0 {
		amount = 1
	}
	var result Access
	if err := c.request(ctx, http.MethodPost, "/access", map[string]any{"user_id": userID, "amount": amount}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Purchase 发起购买。同一 idempotency_key + 相同参数可安全重试。
func (c *Client) Purchase(ctx context.Context, input PurchaseRequest) (*Purchase, error) {
	var result Purchase
	if err := c.request(ctx, http.MethodPost, "/purchase", input, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// PurchaseQuery 用原业务编号查询购买请求，不会创建新单。
func (c *Client) PurchaseQuery(ctx context.Context, userID string, idempotencyKey string) (*PurchaseRecord, error) {
	var result PurchaseRecord
	if err := c.request(ctx, http.MethodPost, "/purchase/query", map[string]any{"user_id": userID, "idempotency_key": idempotencyKey}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Consume 正式核销次数/积分。只有 SUCCEEDED 且 confirmed=true 才能视为已核销。
func (c *Client) Consume(ctx context.Context, input ConsumeRequest) (*Consumption, error) {
	var result Consumption
	if err := c.request(ctx, http.MethodPost, "/consume", input, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Consumption 用原业务编号恢复核销结果。
func (c *Client) Consumption(ctx context.Context, userID string, idempotencyKey string) (*Consumption, error) {
	var result Consumption
	if err := c.request(ctx, http.MethodPost, "/consumption", map[string]any{"user_id": userID, "idempotency_key": idempotencyKey}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// TransactionQuery 读取上游已验签的支付状态；它不是强制实时查询。
func (c *Client) TransactionQuery(ctx context.Context, userID string, idempotencyKey string) (*TransactionStatus, error) {
	var result TransactionStatus
	if err := c.request(ctx, http.MethodPost, "/transactions/query", map[string]any{"user_id": userID, "idempotency_key": idempotencyKey}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) request(ctx context.Context, method string, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("序列化一人付请求失败: %w", err)
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("构造一人付请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: "一人付接口网络异常，结果待确认", Retryable: true}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return &APIError{StatusCode: resp.StatusCode, Code: "READ_ERROR", Message: "读取一人付响应失败，结果待确认", Retryable: true}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &APIError{StatusCode: resp.StatusCode, RequestID: resp.Header.Get("x-request-id")}
		var payload struct {
			Error      string `json:"error"`
			ErrorCode  string `json:"error_code"`
			RequestID  string `json:"request_id"`
			Retryable  bool   `json:"retryable"`
			Capability string `json:"capability"`
		}
		if json.Unmarshal(data, &payload) == nil {
			apiErr.Message = strings.TrimSpace(payload.Error)
			apiErr.Code = strings.TrimSpace(payload.ErrorCode)
			apiErr.Retryable = payload.Retryable || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
			if apiErr.RequestID == "" {
				apiErr.RequestID = payload.RequestID
			}
		}
		if apiErr.Message == "" {
			apiErr.Message = fmt.Sprintf("一人付接口返回 HTTP %d", resp.StatusCode)
		}
		// 仅保留白名单字段，避免把含敏感信息的响应体带进日志。
		apiErr.Body = map[string]any{"error_code": apiErr.Code, "request_id": apiErr.RequestID, "retryable": apiErr.Retryable}
		return apiErr
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &APIError{StatusCode: resp.StatusCode, Code: "INVALID_RESPONSE", Message: "一人付返回了无法解析的数据", Retryable: false, RequestID: resp.Header.Get("x-request-id")}
	}
	return nil
}
