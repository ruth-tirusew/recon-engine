package fineract_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kifiya/recon/internal/fineract"
)

func boolPtr(v bool) *bool { return &v }

func TestParseLoanTransactions_pageItems(t *testing.T) {
	raw := json.RawMessage(`{
		"pageItems": [
			{"id": 65447, "amount": 20800, "date": [2026,6,19], "reversed": false, "note": "test",
			 "type": {"code": "loanTransactionType.repayment", "repayment": true}},
			{"id": 65448, "amount": 100, "date": "2026-06-20", "reversed": true,
			 "type": {"code": "loanTransactionType.repayment", "repayment": true}}
		]
	}`)
	txns, err := fineract.ParseLoanTransactions(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(txns) != 2 {
		t.Fatalf("expected 2 txns, got %d", len(txns))
	}
	if txns[0].ID != 65447 || txns[0].Amount != 20800 || txns[0].Reversed {
		t.Fatalf("unexpected first txn: %+v", txns[0])
	}
	if txns[0].IsRepaymentType == nil || !*txns[0].IsRepaymentType {
		t.Fatalf("expected IsRepaymentType=true on first txn")
	}
	if txns[1].Reversed != true {
		t.Fatalf("expected second txn reversed")
	}
}

func TestPreflightRepaymentAlreadyExists(t *testing.T) {
	repaymentType := map[string]any{"code": "loanTransactionType.repayment", "repayment": true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/fineract-provider/api/v1/loans/9123" || r.URL.Query().Get("associations") != "transactions" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 9123,
			"transactions": []map[string]any{
				{"id": 66076, "amount": 20800, "date": []any{2026, 6, 19}, "reversed": false, "type": repaymentType},
			},
		})
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	ap := fineract.ActionPayload{
		LoanID:  "9123",
		Command: "repayment",
		Body: map[string]string{
			"transactionDate":   "2026-06-19",
			"transactionAmount": "20800",
			"note":              "Recorded from GL reconciliation (MISSING_IN_FINERACT)",
		},
	}
	result, err := fineract.Preflight(context.Background(), client, ap, &fineract.PreflightContext{
		AccountCode: "0002176120201",
		PostingDate: "2026-06-19",
		GLTotal:     20800,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Proceed {
		t.Fatalf("expected skip, got proceed: %+v", result)
	}
	if result.SkipReason != "account_totals_reconcile" || result.ExistingTransactionID != "66076" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

// TestPreflightRepaymentExcludesManuallyReversed verifies that transactions
// flagged manuallyReversed:true (with reversed absent/null, as IFB Fineract
// returns) are excluded from the live repayment total.
func TestPreflightRepaymentExcludesManuallyReversed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 2622,
			"transactions": []map[string]any{
				// Three reversed repayments on the GL date — must all be excluded.
				{"id": 10892, "amount": 19500, "date": []any{2025, 9, 17}, "manuallyReversed": true,
					"type": map[string]any{"code": "loanTransactionType.repayment", "repayment": true}},
				{"id": 47825, "amount": 19500, "date": []any{2025, 9, 17}, "manuallyReversed": true,
					"type": map[string]any{"code": "loanTransactionType.repayment", "repayment": true}},
				{"id": 49410, "amount": 19500, "date": []any{2025, 9, 17}, "manuallyReversed": true,
					"type": map[string]any{"code": "loanTransactionType.repayment", "repayment": true}},
			},
		})
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	ap := fineract.ActionPayload{
		LoanID:  "2622",
		Command: "repayment",
		Body: map[string]string{
			"transactionDate":   "2025-09-17",
			"transactionAmount": "19500",
		},
	}
	result, err := fineract.Preflight(context.Background(), client, ap, &fineract.PreflightContext{
		AccountCode: "0023408720101",
		PostingDate: "2025-09-17",
		GLTotal:     19500,
	})
	if err != nil {
		t.Fatal(err)
	}
	// All live repayments are reversed → live total 0, GL 19500 → proceed and post 19500.
	if !result.Proceed {
		t.Fatalf("expected proceed (GL exceeds reversed-only live), got skip: %+v", result)
	}
	if result.FineractTotal != 0 {
		t.Fatalf("expected FineractTotal=0 (all manuallyReversed), got %.2f", result.FineractTotal)
	}
	if result.PostAmount == nil || *result.PostAmount != 19500 {
		t.Fatalf("expected post_amount 19500, got %+v", result.PostAmount)
	}
}

func TestPreflightRepaymentFineractExceedsGL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 9572,
			"transactions": []map[string]any{
				{"id": 37095, "amount": 8222.5, "date": []any{2026, 3, 26}, "reversed": false, "type": map[string]any{"code": "loanTransactionType.repayment"}},
				{"id": 37096, "amount": 8222.5, "date": []any{2026, 3, 26}, "reversed": false, "type": map[string]any{"code": "loanTransactionType.repayment"}},
			},
		})
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	ap := fineract.ActionPayload{
		LoanID:  "9572",
		Command: "repayment",
		Body: map[string]string{
			"transactionDate":   "2026-03-26",
			"transactionAmount": "8222.5",
		},
	}
	result, err := fineract.Preflight(context.Background(), client, ap, &fineract.PreflightContext{
		AccountCode: "0003044320201",
		PostingDate: "2026-03-26",
		GLTotal:     8222.5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Proceed {
		t.Fatalf("expected skip, got proceed: %+v", result)
	}
	if result.SkipReason != "fineract_exceeds_gl" {
		t.Fatalf("expected fineract_exceeds_gl, got %+v", result)
	}
}

func TestPreflightRepaymentProceedWhenGLExceedsLiveTotal(t *testing.T) {
	repaymentType := map[string]any{"code": "loanTransactionType.repayment", "repayment": true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 10340,
			"transactions": []map[string]any{
				{"id": 40541, "amount": 10000, "date": []any{2026, 4, 15}, "reversed": false, "type": repaymentType},
			},
		})
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	ap := fineract.ActionPayload{
		LoanID:  "10340",
		Command: "repayment",
		Body: map[string]string{
			"transactionDate":   "2026-04-15",
			"transactionAmount": "10000",
			"note":              "Recorded from GL reconciliation (MISSING_IN_FINERACT)",
		},
	}
	result, err := fineract.Preflight(context.Background(), client, ap, &fineract.PreflightContext{
		AccountCode: "0002176120201",
		PostingDate: "2026-04-15",
		GLTotal:     20000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Proceed {
		t.Fatalf("expected proceed, got skip: %+v", result)
	}
	if result.PostAmount == nil || *result.PostAmount != 10000 {
		t.Fatalf("expected post_amount 10000, got %+v", result.PostAmount)
	}
}

// TestPreflightRepaymentIFBMultiComponent verifies that IFB-style multi-component
// transactions (e.g. profit collection posted alongside principal repayment, both
// on the same date with repayment:false on the companion entry) are not double-counted.
func TestPreflightRepaymentIFBMultiComponent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 5916,
			"transactions": []map[string]any{
				// The genuine repayment — should be counted.
				{"id": 8001, "amount": 32000, "date": []any{2026, 3, 26}, "reversed": false,
					"type": map[string]any{"code": "loanTransactionType.repayment", "repayment": true}},
				// IFB profit-collection companion entry — must NOT be counted.
				{"id": 8002, "amount": 32000, "date": []any{2026, 3, 26}, "reversed": false,
					"type": map[string]any{"code": "loanTransactionType.profitCollection", "repayment": false}},
				// IFB service-fee companion — must NOT be counted.
				{"id": 8003, "amount": 32000, "date": []any{2026, 3, 26}, "reversed": false,
					"type": map[string]any{"code": "loanTransactionType.chargePayment", "repayment": false}},
			},
		})
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	ap := fineract.ActionPayload{
		LoanID:  "5916",
		Command: "repayment",
		Body: map[string]string{
			"transactionDate":   "2026-03-26",
			"transactionAmount": "32000",
		},
	}
	result, err := fineract.Preflight(context.Background(), client, ap, &fineract.PreflightContext{
		AccountCode: "0012035720201",
		PostingDate: "2026-03-26",
		GLTotal:     32000,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Live total should be 32000 (only the repayment txn), matching GL — skip.
	if result.Proceed {
		t.Fatalf("expected skip (totals reconcile), got proceed: %+v", result)
	}
	if result.SkipReason != "account_totals_reconcile" {
		t.Fatalf("expected account_totals_reconcile, got %q — FineractTotal=%.2f", result.SkipReason, result.FineractTotal)
	}
	if result.FineractTotal != 32000 {
		t.Fatalf("expected FineractTotal=32000, got %.2f (companion txns being double-counted)", result.FineractTotal)
	}
}

func TestGetLoanTransactionsAssociationsFallback(t *testing.T) {
	repaymentType := map[string]any{"repayment": true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/fineract-provider/api/v1/loans/10340" && r.URL.Query().Get("associations") == "transactions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 10340,
				"transactions": []map[string]any{
					{"id": 70001, "amount": 10000, "date": []any{2026, 4, 15}, "reversed": false, "type": repaymentType},
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	raw, err := client.GetLoanTransactions(context.Background(), "10340")
	if err != nil {
		t.Fatal(err)
	}
	txns, err := fineract.ParseLoanTransactions(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(txns) != 1 || txns[0].ID != 70001 {
		t.Fatalf("unexpected txns: %+v", txns)
	}
}

func TestGetLoanTransactionsPaginatedFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/fineract-provider/api/v1/loans/10340" && r.URL.Query().Get("associations") == "transactions":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/fineract-provider/api/v1/loans/10340/transactions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pageItems": []map[string]any{
					{"id": 70002, "amount": 500, "date": []any{2026, 4, 16}, "reversed": false,
						"type": map[string]any{"repayment": true}},
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	raw, err := client.GetLoanTransactions(context.Background(), "10340")
	if err != nil {
		t.Fatal(err)
	}
	txns, err := fineract.ParseLoanTransactions(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(txns) != 1 || txns[0].ID != 70002 {
		t.Fatalf("unexpected txns: %+v", txns)
	}
}

func TestPreflightReverseMissingTransaction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 6140, "transactions": []any{}})
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	ap := fineract.ActionPayload{
		LoanID:        "6140",
		TransactionID: "99999",
		Command:       "adjust",
	}
	_, err := fineract.Preflight(context.Background(), client, ap, nil)
	if err == nil {
		t.Fatal("expected error when transaction missing")
	}
}

func TestPreflightReverseAlreadyReversed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 6140,
			"transactions": []map[string]any{
				{"id": 65444, "amount": 32000, "date": []any{2026, 3, 26}, "reversed": true},
			},
		})
	}))
	defer srv.Close()

	client := fineract.NewClient(srv.URL, "default", nil)
	ap := fineract.ActionPayload{
		LoanID:        "6140",
		TransactionID: "65444",
		Command:       "adjust",
	}
	result, err := fineract.Preflight(context.Background(), client, ap, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Proceed || result.SkipReason != "already_reversed" {
		t.Fatalf("unexpected result: %+v", result)
	}
}
