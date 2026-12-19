package payment

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type PlategaProvider struct {
	mID     string
	secret  string
	client  *http.Client
	baseURL string
}

func NewPlategaProvider(mID, secret string) *PlategaProvider {
	return &PlategaProvider{
		mID:     mID,
		secret:  secret,
		client:  &http.Client{Timeout: 10 * time.Second},
		baseURL: "https://app.platega.io",
	}
}

func (p *PlategaProvider) ID() string {
	return "platega"
}

func (p *PlategaProvider) ValidateWebhook(r *http.Request) bool {
	if p.secret == "" || p.mID == "" {
		return false
	}
	secretHeader := r.Header.Get("X-Secret")
	if secretHeader == "" || subtle.ConstantTimeCompare([]byte(secretHeader), []byte(p.secret)) != 1 {
		return false
	}
	merchantHeader := r.Header.Get("X-MerchantId")
	if merchantHeader == "" || subtle.ConstantTimeCompare([]byte(merchantHeader), []byte(p.mID)) != 1 {
		return false
	}
	return true
}

type payDetails struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}
type payMeta struct {
	OrderID  string `json:"orderId,omitempty"`
	UserID   string `json:"userId"`
	UserName string `json:"userName"`
}
type plategaReq struct {
	PaymentMethod  int        `json:"paymentMethod"`
	PaymentDetails payDetails `json:"paymentDetails"`
	Description    string     `json:"description"`
	Return         string     `json:"return"`
	Payload        string     `json:"payload,omitempty"`
	Metadata       payMeta    `json:"metadata"`
}
type plategaRes struct {
	TransactionID string `json:"transactionId"`
	Redirect      string `json:"redirect"`
	URL           string `json:"url"`
}
type statusRes struct {
	Status         string     `json:"status"`
	PaymentDetails payDetails `json:"paymentDetails"`
}

func (p *PlategaProvider) CreateInvoice(ctx context.Context, req InvoiceRequest) (InvoiceResponse, error) {
	if len(req.OrderID) > PlategaPayloadMaxBytes {
		return InvoiceResponse{}, ErrExactConfig
	}
	baseURL := p.baseURL
	if baseURL == "" {
		baseURL = "https://app.platega.io"
	}
	apiURL := baseURL + "/transaction/process"
	body := plategaReq{
		PaymentMethod:  2,
		PaymentDetails: payDetails{Amount: req.Amount, Currency: "RUB"},
		Description:    req.Description,
		Return:         req.ReturnURL,
		Payload:        req.OrderID, // export/GET preserve payload, not metadata
		Metadata:       payMeta{OrderID: req.OrderID, UserID: req.UserID, UserName: "@" + req.UserName},
	}

	if body.Return == "" && req.BotName != "" {
		body.Return = "https://t.me/" + req.BotName
	}
	jsonBytes, err := json.Marshal(body)
	if err != nil {
		return InvoiceResponse{}, fmt.Errorf("failed to marshal request body: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", apiURL, bytes.NewBuffer(jsonBytes))
	if err != nil {
		return InvoiceResponse{}, err
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-MerchantId", p.mID)
	httpReq.Header.Set("X-Secret", p.secret)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return InvoiceResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return InvoiceResponse{}, fmt.Errorf("API HTTP %s", resp.Status)
	}

	var res plategaRes
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return InvoiceResponse{}, err
	}

	payURL := res.Redirect
	if res.URL != "" {
		payURL = res.URL
	}

	return InvoiceResponse{TransactionID: res.TransactionID, PayURL: payURL}, nil
}

func (p *PlategaProvider) CheckPayment(ctx context.Context, txID string) (Status, float64, error) {
	baseURL := p.baseURL
	if baseURL == "" {
		baseURL = "https://app.platega.io"
	}
	apiURL := baseURL + "/transaction/" + txID
	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return StatusFailed, 0, err
	}
	req.Header.Set("X-MerchantId", p.mID)
	req.Header.Set("X-Secret", p.secret)

	resp, err := p.client.Do(req)
	if err != nil {
		return StatusFailed, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return StatusFailed, 0, fmt.Errorf("API HTTP %s", resp.Status)
	}

	var res statusRes
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return StatusFailed, 0, err
	}

	if res.Status == "CONFIRMED" {
		if res.PaymentDetails.Currency != "RUB" {
			return StatusFailed, 0, fmt.Errorf("unexpected payment currency")
		}
		return StatusPaid, res.PaymentDetails.Amount, nil
	}
	if res.Status == "CANCELED" || res.Status == "CANCELLED" || res.Status == "EXPIRED" || res.Status == "FAILED" {
		return StatusFailed, res.PaymentDetails.Amount, nil
	}
	if res.Status == "PENDING" {
		return StatusPending, res.PaymentDetails.Amount, nil
	}
	return StatusFailed, 0, fmt.Errorf("unrecognized provider payment status")
}
