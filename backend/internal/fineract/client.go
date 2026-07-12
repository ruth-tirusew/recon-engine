package fineract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kifiya/recon/internal/models"
)

type Client struct {
	baseURL    string
	tenantID   string
	httpClient *http.Client
	auth       Authenticator
}

type Authenticator interface {
	Apply(req *http.Request) error
}

type BasicAuth struct {
	Username string
	Password string
}

func (b BasicAuth) Apply(req *http.Request) error {
	req.SetBasicAuth(b.Username, b.Password)
	return nil
}

type OAuth2Auth struct {
	tokenURL     string
	clientID     string
	clientSecret string
	realm        string

	mu          sync.RWMutex
	accessToken string
	expiresAt   time.Time
	httpClient  *http.Client
}

func NewOAuth2Auth(tokenURL, clientID, clientSecret, realm string) *OAuth2Auth {
	return &OAuth2Auth{
		tokenURL:     tokenURL,
		clientID:     clientID,
		clientSecret: clientSecret,
		realm:        realm,
		httpClient:   &http.Client{Timeout: 30 * time.Second},
	}
}

func (o *OAuth2Auth) Apply(req *http.Request) error {
	token, err := o.getToken(context.Background())
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return nil
}

func (o *OAuth2Auth) getToken(ctx context.Context) (string, error) {
	o.mu.RLock()
	if o.accessToken != "" && time.Now().Before(o.expiresAt.Add(-30*time.Second)) {
		t := o.accessToken
		o.mu.RUnlock()
		return t, nil
	}
	o.mu.RUnlock()

	o.mu.Lock()
	defer o.mu.Unlock()
	if o.accessToken != "" && time.Now().Before(o.expiresAt.Add(-30*time.Second)) {
		return o.accessToken, nil
	}

	body := fmt.Sprintf("grant_type=client_credentials&client_id=%s&client_secret=%s", o.clientID, o.clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.tokenURL, bytes.NewBufferString(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("oauth token error %d: %s", resp.StatusCode, string(b))
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return "", err
	}
	o.accessToken = tok.AccessToken
	o.expiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	return o.accessToken, nil
}

// TokenRefresher runs background token refresh with backoff.
type TokenRefresher struct {
	auth   *OAuth2Auth
	stopCh chan struct{}
}

func StartTokenRefresher(auth *OAuth2Auth) *TokenRefresher {
	r := &TokenRefresher{auth: auth, stopCh: make(chan struct{})}
	go r.run()
	return r
}

func (r *TokenRefresher) Stop() { close(r.stopCh) }

func (r *TokenRefresher) run() {
	backoff := time.Second
	for {
		select {
		case <-r.stopCh:
			return
		default:
		}
		_, err := r.auth.getToken(context.Background())
		if err != nil {
			time.Sleep(backoff)
			if backoff < time.Minute {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		time.Sleep(5 * time.Minute)
	}
}

func NewClient(baseURL, tenantID string, auth Authenticator) *Client {
	return &Client{
		baseURL:    baseURL,
		tenantID:   tenantID,
		httpClient: &http.Client{Timeout: 60 * time.Second},
		auth:       auth,
	}
}

func (c *Client) GetLoan(ctx context.Context, loanID string) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/loans/%s", loanID), nil)
}

// GetLoanTransactions returns loan transaction rows for preflight checks.
// Per Fineract legacy API, transactions are included on loan retrieve via
// associations — there is no GET list on /loans/{id}/transactions (POST only).
// See: https://fineract.apache.org/docs/legacy/index.html#loans_retrieve
func (c *Client) GetLoanTransactions(ctx context.Context, loanID string) (json.RawMessage, error) {
	raw, status, err := c.doWithStatus(ctx, http.MethodGet, fmt.Sprintf("/loans/%s?associations=transactions", loanID), nil)
	if err != nil {
		return nil, err
	}
	// Newer Fineract builds may expose a paginated transactions sub-resource.
	if status == http.StatusMethodNotAllowed || status == http.StatusNotFound {
		raw, status, err = c.doWithStatus(ctx, http.MethodGet, fmt.Sprintf("/loans/%s/transactions", loanID), nil)
		if err != nil {
			return nil, err
		}
	}
	if status >= 400 {
		return raw, fmt.Errorf("fineract error %d: %s", status, string(raw))
	}
	return raw, nil
}

func (c *Client) PostLoanTransaction(ctx context.Context, loanID, command string, payload any) (json.RawMessage, int, error) {
	path := fmt.Sprintf("/loans/%s/transactions?command=%s", loanID, command)
	return c.doWithStatus(ctx, http.MethodPost, path, payload)
}

// AdjustTransaction reverses/adjusts a loan transaction per Fineract legacy API
// (POST /loans/{loanId}/transactions/{transactionId} — no command query param).
// See: https://fineract.apache.org/docs/legacy/index.html#loans_transaction_adjust
func (c *Client) AdjustTransaction(ctx context.Context, loanID, transactionID string, payload any) (json.RawMessage, int, error) {
	path := fmt.Sprintf("/loans/%s/transactions/%s", loanID, transactionID)
	return c.doWithStatus(ctx, http.MethodPost, path, payload)
}

func (c *Client) do(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	raw, status, err := c.doWithStatus(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return raw, fmt.Errorf("fineract error %d: %s", status, string(raw))
	}
	return raw, nil
}

func (c *Client) doWithStatus(ctx context.Context, method, path string, body any) (json.RawMessage, int, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(b)
	}
	url := c.baseURL + "/fineract-provider/api/v1" + path
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Fineract-Platform-TenantId", c.tenantID)
	if c.auth != nil {
		if err := c.auth.Apply(req); err != nil {
			return nil, 0, err
		}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return json.RawMessage(raw), resp.StatusCode, nil
}

type ActionPayload struct {
	LoanID        string `json:"loan_id"`
	TransactionID string `json:"transaction_id,omitempty"`
	Command       string `json:"command"`
	Body          any    `json:"body,omitempty"`
	DryRun        bool   `json:"dry_run"`
}

const (
	reversalNote        = "Reversal for MISSING_IN_GL reconciliation"
	recordNote          = "Recorded from GL reconciliation (MISSING_IN_FINERACT)"
	dayDriftNote        = "Adjust date to match GL posting date (DAY_DRIFT reconciliation)"
	amountEpsilon       = 0.01
	assignmentAmbiguous = "ambiguous"
)

// BuildReversalPayloads builds Fineract 1.8.x adjust payloads for each transaction id in evidence.
func BuildReversalPayloads(evidence json.RawMessage) ([]*ActionPayload, error) {
	var ev map[string]any
	if err := json.Unmarshal(evidence, &ev); err != nil {
		return nil, err
	}
	loanID, _ := ev["loan_id"].(string)
	if loanID == "" {
		return nil, fmt.Errorf("missing loan_id in evidence")
	}
	txIDs := transactionIDsFromEvidence(ev)
	if len(txIDs) == 0 {
		return nil, fmt.Errorf("missing fineract transaction id in evidence")
	}

	txDate, _ := ev["transaction_date"].(string)
	if txDate == "" {
		txDate = time.Now().UTC().Format("2006-01-02")
	}

	payloads := make([]*ActionPayload, 0, len(txIDs))
	for _, txID := range txIDs {
		payloads = append(payloads, &ActionPayload{
			LoanID:        loanID,
			TransactionID: txID,
			Command:       "adjust",
			Body: map[string]string{
				"locale":            "en",
				"dateFormat":        "yyyy-MM-dd",
				"transactionDate":   txDate,
				"transactionAmount": "0",
				"note":              reversalNote,
			},
			DryRun: true,
		})
	}
	return payloads, nil
}

// BuildDayDriftAdjustPayload builds a Fineract 1.8.x adjust payload to align a loan
// transaction date with the GL posting date (POST /loans/{loanId}/transactions/{transactionId}).
func BuildDayDriftAdjustPayload(evidence json.RawMessage, flagAmount *float64, fineractReference *string) (*ActionPayload, error) {
	var ev map[string]any
	if err := json.Unmarshal(evidence, &ev); err != nil {
		return nil, err
	}

	loanID, _ := ev["loan_id"].(string)
	if loanID == "" {
		return nil, fmt.Errorf("missing loan_id in evidence")
	}

	txID, err := firstTransactionIDFromEvidence(ev, fineractReference)
	if err != nil {
		return nil, err
	}

	txDate, _ := ev["gl_posting_date"].(string)
	if txDate == "" {
		return nil, fmt.Errorf("missing gl_posting_date in evidence")
	}

	amount, err := amountFromEvidence(ev, flagAmount)
	if err != nil {
		return nil, err
	}

	note := dayDriftNote
	if ref := glReferenceFromEvidence(ev); ref != "" {
		note = fmt.Sprintf("%s; GL ref %s", dayDriftNote, ref)
	}

	return &ActionPayload{
		LoanID:        loanID,
		TransactionID: txID,
		Command:       "adjust",
		Body: map[string]string{
			"locale":            "en",
			"dateFormat":        "yyyy-MM-dd",
			"transactionDate":   txDate,
			"transactionAmount": formatFineractAmount(amount),
			"note":              note,
		},
		DryRun: true,
	}, nil
}

// BuildRecordTransactionPayload builds a Fineract repayment for GL entries missing in Fineract.
func BuildRecordTransactionPayload(evidence json.RawMessage, flagAmount *float64) (*ActionPayload, error) {
	var ev map[string]any
	if err := json.Unmarshal(evidence, &ev); err != nil {
		return nil, err
	}

	status, _ := ev["assignment_status"].(string)
	if status == assignmentAmbiguous {
		return nil, fmt.Errorf("ambiguous loan assignment — manual review required")
	}

	loanID, _ := ev["loan_id"].(string)
	if loanID == "" {
		loanID, _ = ev["possible_loan_id"].(string)
	}
	if loanID == "" {
		return nil, fmt.Errorf("missing loan_id in evidence")
	}

	amount, err := amountFromEvidence(ev, flagAmount)
	if err != nil {
		return nil, err
	}

	txDate, _ := ev["posting_date"].(string)
	if txDate == "" {
		txDate, _ = ev["transaction_date"].(string)
	}
	if txDate == "" {
		txDate = time.Now().UTC().Format("2006-01-02")
	}

	note := recordNote
	if ref := glReferenceFromEvidence(ev); ref != "" {
		note = fmt.Sprintf("%s; GL ref %s", recordNote, ref)
	}

	return &ActionPayload{
		LoanID:  loanID,
		Command: "repayment",
		Body: map[string]string{
			"locale":            "en",
			"dateFormat":        "yyyy-MM-dd",
			"transactionDate":   txDate,
			"transactionAmount": formatFineractAmount(amount),
			"note":              note,
		},
		DryRun: true,
	}, nil
}

func amountFromEvidence(ev map[string]any, flagAmount *float64) (float64, error) {
	if flagAmount != nil && *flagAmount > amountEpsilon {
		return *flagAmount, nil
	}
	for _, key := range []string{"daily_difference", "amount"} {
		if v, ok := ev[key]; ok {
			if amount, ok := numericAmount(v); ok && amount > amountEpsilon {
				return amount, nil
			}
		}
	}
	return 0, fmt.Errorf("missing amount in evidence")
}

func numericAmount(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n)
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func glReferenceFromEvidence(ev map[string]any) string {
	if ref, ok := ev["reference_id"].(string); ok && ref != "" {
		return ref
	}
	if ref, ok := ev["gl_entry_id"].(string); ok && ref != "" {
		return ref
	}
	return ""
}

func formatFineractAmount(amount float64) string {
	s := strconv.FormatFloat(amount, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s
}

// BuildReversalPayload returns the first reversal payload for a flag.
func BuildReversalPayload(evidence json.RawMessage) (*ActionPayload, error) {
	payloads, err := BuildReversalPayloads(evidence)
	if err != nil {
		return nil, err
	}
	return payloads[0], nil
}

func firstTransactionIDFromEvidence(ev map[string]any, fineractReference *string) (string, error) {
	ids := transactionIDsFromEvidence(ev)
	if len(ids) > 0 {
		return ids[0], nil
	}
	if fineractReference != nil && *fineractReference != "" {
		return *fineractReference, nil
	}
	return "", fmt.Errorf("missing fineract transaction id in evidence")
}

func transactionIDsFromEvidence(ev map[string]any) []string {
	if txID, ok := ev["transaction_id"].(string); ok && txID != "" {
		return []string{txID}
	}
	raw, ok := ev["fineract_transaction_ids"]
	if !ok {
		return nil
	}
	switch ids := raw.(type) {
	case []any:
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			if s, ok := id.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			if id != "" {
				out = append(out, id)
			}
		}
		return out
	default:
		return nil
	}
}

func RequiresApproval(issueCode string) bool {
	switch issueCode {
	case models.IssueMissingInFineract, models.IssueMissingInGL, models.IssueDuplicateActiveLoan, models.IssueErroneousReopen:
		return true
	default:
		return false
	}
}
