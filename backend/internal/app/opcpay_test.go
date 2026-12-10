package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"yingce/backend/internal/model"
	"yingce/backend/internal/opcpay"
	"yingce/backend/internal/repository"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type opcpayTestUpstream struct {
	purchaseCalls   atomic.Int64
	consumeCalls    atomic.Int64
	transactionPaid atomic.Bool
	accessGranted   atomic.Bool
}

func newOpcpayTestService(t *testing.T, upstream *opcpayTestUpstream) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+newID()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.OpcpayPurchase{}, &model.OpcpayConsumption{}, &model.CreditAccount{}, &model.CreditLedgerEntry{}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/capabilities":
			_, _ = w.Write([]byte(`{"api_version":"1.1.2","provider_configured":true,"capabilities":{"purchase_entry":true,"entitlement_query":true,"consumption":true,"purchase_request_query":true,"transaction_query":true}}`))
		case "/product":
			_, _ = w.Write([]byte(`{"capability_status":"ENABLED","product_name":"测试套餐","billing_mode":"QUANTITY","quota_unit":"COUNT","charging_options":[{"sku_id":"sku-1","plan_id":"plan-1","display_name":"10 次","billing_mode":"QUANTITY","price":"9.90","currency":"CNY","price_version":1,"entitlement_rule":"QUOTA","quota_unit":"COUNT","quota_amount":10}]}`))
		case "/access":
			granted := upstream.accessGranted.Load()
			remaining := 9
			_, _ = w.Write([]byte(`{"access_granted":` + boolText(granted) + `,"requires_consumption":true,"decision":"` + map[bool]string{true: "ALLOW", false: "PURCHASE_REQUIRED"}[granted] + `","purchase_url":"https://pay.example/insufficient","quota_unit":"COUNT","remaining":` + opcpayTestItoa(remaining) + `}`))
		case "/purchase":
			upstream.purchaseCalls.Add(1)
			_, _ = w.Write([]byte(`{"status":"READY","idempotency_key":"ignored","purchase_url":"https://pay.example/ready","purchase_qr_code":"qr-data","expire_time":"2026-12-05T23:59:59+08:00","confirmed":false}`))
		case "/purchase/query":
			_, _ = w.Write([]byte(`{"id":"p","kind":"purchase","idempotency_key":"biz","status":"READY","user_id":"user-1","response":{"status":"READY","purchase_url":"https://pay.example/ready","confirmed":false}}`))
		case "/transactions/query":
			status := "PENDING"
			if upstream.transactionPaid.Load() {
				status = "PAID"
			}
			_, _ = w.Write([]byte(`{"idempotency_key":"biz","status":"` + status + `","checked_at":"2026-12-05T20:00:00+08:00"}`))
		case "/consume":
			upstream.consumeCalls.Add(1)
			_, _ = w.Write([]byte(`{"status":"SUCCEEDED","confirmed":true,"idempotency_key":"opcc","remaining":8}`))
		case "/consumption":
			_, _ = w.Write([]byte(`{"status":"SUCCEEDED","confirmed":true,"idempotency_key":"opcc","remaining":8}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	previous := opcpayClientFactory
	opcpayClientFactory = func() (*opcpay.Client, error) {
		return opcpay.New(opcpay.Config{APIKey: "k", BaseURL: server.URL, HTTPClient: server.Client()})
	}
	t.Cleanup(func() { opcpayClientFactory = previous })

	return New(repository.New(db), t.TempDir())
}

func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func opcpayTestItoa(value int) string {
	payload, _ := json.Marshal(value)
	return string(payload)
}

func newEmptyTestService(t *testing.T) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+newID()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	return New(repository.New(db), t.TempDir())
}

func TestOpcpayOverviewNotConfigured(t *testing.T) {
	previous := opcpayClientFactory
	opcpayClientFactory = func() (*opcpay.Client, error) { return nil, opcpay.ErrNotConfigured }
	t.Cleanup(func() { opcpayClientFactory = previous })
	svc := newEmptyTestService(t)
	overview, err := svc.OpcpayOverview(context.Background(), &model.User{ID: "u-1"})
	if err != nil {
		t.Fatal(err)
	}
	if overview.Configured || overview.Message == "" {
		t.Fatalf("unconfigured overview must be explicit: %+v", overview)
	}
}

func TestOpcpayPurchaseIsIdempotentAndPaymentNeedsVerifiedPaid(t *testing.T) {
	upstream := &opcpayTestUpstream{}
	svc := newOpcpayTestService(t, upstream)
	user := &model.User{ID: "user-1"}

	first, err := svc.OpcpayCreatePurchase(context.Background(), user, OpcpayPurchaseRequest{ActionID: "action-0001", SKUID: "sku-1"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != string(model.OpcpayPurchaseReady) || first.PurchaseURL == "" {
		t.Fatalf("unexpected purchase %+v", first)
	}
	if first.Confirmed {
		t.Fatal("READY must not be treated as paid")
	}
	second, err := svc.OpcpayCreatePurchase(context.Background(), user, OpcpayPurchaseRequest{ActionID: "action-0001", SKUID: "sku-1"})
	if err != nil {
		t.Fatal(err)
	}
	if second.BusinessNo != first.BusinessNo {
		t.Fatalf("same action must reuse business number: %s vs %s", first.BusinessNo, second.BusinessNo)
	}
	if calls := upstream.purchaseCalls.Load(); calls != 1 {
		t.Fatalf("retry must not create a new purchase, calls=%d", calls)
	}

	upstream.transactionPaid.Store(true)
	status, err := svc.OpcpayPurchaseStatus(context.Background(), user, first.BusinessNo)
	if err != nil {
		t.Fatal(err)
	}
	if status.TransactionStatus != "PAID" || !status.Confirmed {
		t.Fatalf("verified PAID should confirm payment: %+v", status)
	}
}

func TestOpcpayPaidPurchaseCreditsSiteWalletOnce(t *testing.T) {
	svc := newOpcpayTestService(t, &opcpayTestUpstream{})
	record := &model.OpcpayPurchase{
		ID:                newID(),
		BusinessNo:        "opcpaid-" + newID(),
		ActionID:          "action-paid-1",
		UserID:            "user-1",
		PlanName:          "积分包1",
		QuotaUnit:         "POINT",
		QuotaAmount:       100,
		Status:            model.OpcpayPurchaseReady,
		Confirmed:         true,
		TransactionStatus: "PAID",
	}
	if err := svc.repo.CreateOpcpayPurchase(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if err := svc.syncOpcpayPurchaseCredits(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	account, err := svc.repo.CreditAccount("user-1")
	if err != nil {
		t.Fatal(err)
	}
	if account.AvailableMicrocredits != 100*opcpayMicrocreditsPerPoint {
		t.Fatalf("expected 100 credits, got %d", account.AvailableMicrocredits)
	}
	// 重复轮询/重启后再次同步不能重复加积分。
	if err := svc.syncOpcpayPurchaseCredits(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	account, err = svc.repo.CreditAccount("user-1")
	if err != nil {
		t.Fatal(err)
	}
	if account.AvailableMicrocredits != 100*opcpayMicrocreditsPerPoint {
		t.Fatalf("credit sync must be idempotent, got %d", account.AvailableMicrocredits)
	}
}

func TestOpcpayConsumeReusesBusinessNumberWhenUnknown(t *testing.T) {
	upstream := &opcpayTestUpstream{}
	svc := newOpcpayTestService(t, upstream)
	user := &model.User{ID: "user-1"}

	first, err := svc.OpcpayConsume(context.Background(), user, OpcpayConsumeRequest{ActionID: "action-consume-1", Amount: 1, Reason: "视频生成"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != string(model.OpcpayConsumptionSucceeded) || !first.Confirmed {
		t.Fatalf("expected confirmed success: %+v", first)
	}
	second, err := svc.OpcpayConsume(context.Background(), user, OpcpayConsumeRequest{ActionID: "action-consume-1", Amount: 1, Reason: "视频生成"})
	if err != nil {
		t.Fatal(err)
	}
	if second.BusinessNo != first.BusinessNo {
		t.Fatalf("same action must reuse business number: %s vs %s", first.BusinessNo, second.BusinessNo)
	}
	if calls := upstream.consumeCalls.Load(); calls != 1 {
		t.Fatalf("confirmed success must not consume twice, calls=%d", calls)
	}
}

func TestOpcpayTaskGateDisabledByDefault(t *testing.T) {
	t.Setenv("opcpay_gate", "")
	svc := newEmptyTestService(t)
	if err := svc.OpcpayTaskGate(context.Background(), &model.User{ID: "u"}, "canvas_video", "idem-0001"); err != nil {
		t.Fatalf("gate must be a no-op when disabled: %v", err)
	}
}

func TestOpcpayTaskGateFailsClosedWhenKeyMissing(t *testing.T) {
	t.Setenv("opcpay_gate", "video")
	t.Setenv("opcpay_credit_sync", "false")
	svc := newOpcpayTestService(t, &opcpayTestUpstream{})
	previous := opcpayClientFactory
	opcpayClientFactory = func() (*opcpay.Client, error) { return nil, nil }
	t.Cleanup(func() { opcpayClientFactory = previous })

	err := svc.OpcpayTaskGate(context.Background(), &model.User{ID: "user-1"}, "canvas_video", "idem-missing-key")
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("gate must fail closed when key is missing, got %v", err)
	}
}

func TestOpcpayTaskGateRequiresPurchaseWhenAccessDenied(t *testing.T) {
	t.Setenv("opcpay_gate", "video")
	t.Setenv("opcpay_credit_sync", "false")
	upstream := &opcpayTestUpstream{}
	svc := newOpcpayTestService(t, upstream)

	err := svc.OpcpayTaskGate(context.Background(), &model.User{ID: "user-1"}, "canvas_video", "idem-0001")
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Status != http.StatusPaymentRequired {
		t.Fatalf("expected 402, got %#v", err)
	}
	if url, _ := appErr.Details["purchaseUrl"].(string); url == "" {
		t.Fatalf("purchase link missing: %+v", appErr.Details)
	}
}

func TestOpcpayTaskGateConsumesWithStableBusinessNumber(t *testing.T) {
	t.Setenv("opcpay_gate", "video")
	t.Setenv("opcpay_credit_sync", "false")
	upstream := &opcpayTestUpstream{}
	upstream.accessGranted.Store(true)
	svc := newOpcpayTestService(t, upstream)

	if err := svc.OpcpayTaskGate(context.Background(), &model.User{ID: "user-1"}, "canvas_video", "idem-0001"); err != nil {
		t.Fatalf("gate: %v", err)
	}
	if err := svc.OpcpayTaskGate(context.Background(), &model.User{ID: "user-1"}, "canvas_video", "idem-0001"); err != nil {
		t.Fatalf("retry gate: %v", err)
	}
	if calls := upstream.consumeCalls.Load(); calls != 1 {
		t.Fatalf("same task idempotency key must not consume twice, calls=%d", calls)
	}
}

func TestOpcpaySelectionRejectsUnknownSKU(t *testing.T) {
	product := &opcpay.Product{CapabilityStatus: "ENABLED", ChargingOptions: []opcpay.ChargingOption{{SKUID: "sku-1"}}}
	if _, err := selectOpcpayPlan(product, "sku-x"); err == nil || !strings.Contains(err.Error(), "套餐已更新") {
		t.Fatalf("unexpected err: %v", err)
	}
}
