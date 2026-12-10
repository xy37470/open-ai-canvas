package opcpay

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestClient(t *testing.T, handler http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	client, err := New(Config{APIKey: "test-key", BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return client, server
}

func TestFromEnvRequiresKey(t *testing.T) {
	t.Setenv(APIKeyEnv, "")
	if _, err := FromEnv(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("want ErrNotConfigured, got %v", err)
	}
}

func TestNewRejectsNonHTTPS(t *testing.T) {
	if _, err := New(Config{APIKey: "k", BaseURL: "http://example.com"}); err == nil {
		t.Fatal("expected http base to be rejected")
	}
}

func TestPurchaseSendsServerIdentityAndIdempotencyKey(t *testing.T) {
	var gotAuth string
	var gotPath string
	var gotBody PurchaseRequest
	client, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"READY","idempotency_key":"biz-1","purchase_url":"https://pay.example/qr","expire_time":"2026-12-05T12:00:00+08:00","confirmed":false}`))
	}))

	result, err := client.Purchase(context.Background(), PurchaseRequest{UserID: "user-1", IdempotencyKey: "biz-1", SKUID: "sku-1"})
	if err != nil {
		t.Fatalf("Purchase: %v", err)
	}
	if gotAuth != "Bearer test-key" {
		t.Fatalf("unexpected auth header %q", gotAuth)
	}
	if gotPath != "/purchase" {
		t.Fatalf("unexpected path %q", gotPath)
	}
	if gotBody.UserID != "user-1" || gotBody.IdempotencyKey != "biz-1" || gotBody.SKUID != "sku-1" {
		t.Fatalf("unexpected body %+v", gotBody)
	}
	if result.Status != "READY" || result.PurchaseURL == "" || result.Confirmed {
		t.Fatalf("unexpected result %+v", result)
	}
}

func TestAPIErrorDistinguishesAuthFromBalance(t *testing.T) {
	client, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-request-id", "req-9")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"权益不足","error_code":"ENTITLEMENT_REQUIRED","request_id":"req-9","retryable":false}`))
	}))
	_, err := client.Access(context.Background(), "user-1", 1)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("want APIError, got %v", err)
	}
	if apiErr.StatusCode != http.StatusForbidden || apiErr.Code != "ENTITLEMENT_REQUIRED" || apiErr.RequestID != "req-9" || apiErr.Retryable {
		t.Fatalf("unexpected error %+v", apiErr)
	}
	if !apiErr.IsAuthError() {
		t.Fatal("403 should project as auth/permission error")
	}
	if !strings.Contains(apiErr.Error(), "ENTITLEMENT_REQUIRED") {
		t.Fatalf("error should expose code: %s", apiErr.Error())
	}
}

func TestInvalidJSONIsNotRetryable(t *testing.T) {
	client, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	}))
	_, err := client.Capabilities(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "INVALID_RESPONSE" || apiErr.Retryable {
		t.Fatalf("unexpected error %#v", err)
	}
}

func TestConsumptionOnlyConfirmedIsSuccess(t *testing.T) {
	client, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"PROCESSING","confirmed":false,"idempotency_key":"c-1","remaining":7}`))
	}))
	result, err := client.Consume(context.Background(), ConsumeRequest{UserID: "u", IdempotencyKey: "c-1", Amount: 1, Reason: "视频生成"})
	if err != nil {
		t.Fatalf("Consume: %v", err)
	}
	if result.Status != "PROCESSING" || result.Confirmed {
		t.Fatalf("processing must not be treated as success: %+v", result)
	}
	if result.Remaining == nil || *result.Remaining != 7 {
		t.Fatalf("remaining not parsed: %+v", result)
	}
}

func TestTransactionStatusPaid(t *testing.T) {
	client, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"idempotency_key":"biz-1","status":"PAID","trade_no":"T1","checked_at":"2026-12-05T10:00:00+08:00"}`))
	}))
	result, err := client.TransactionQuery(context.Background(), "u", "biz-1")
	if err != nil {
		t.Fatalf("TransactionQuery: %v", err)
	}
	if result.Status != "PAID" || result.CheckedAt == nil {
		t.Fatalf("unexpected status %+v", result)
	}
}
