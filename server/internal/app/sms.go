package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// SMSSender delivers OTP codes.
type SMSSender interface {
	SendOTP(ctx context.Context, phone, code string) error
}

// consoleSMS logs the code. Only for local development (DEV_MODE=true).
type consoleSMS struct{}

func (consoleSMS) SendOTP(_ context.Context, phone, code string) error {
	slog.Warn("DEV OTP (never in production)", "phone", phone, "code", code)
	return nil
}

// msg91SMS sends the OTP through MSG91's OTP API using a DLT-approved template.
type msg91SMS struct {
	authKey, templateID string
	client              *http.Client
}

func (m msg91SMS) SendOTP(ctx context.Context, phone, code string) error {
	body, _ := json.Marshal(map[string]string{"otp": code})
	url := fmt.Sprintf("https://control.msg91.com/api/v5/otp?template_id=%s&mobile=%s", m.templateID, strings.TrimPrefix(phone, "+"))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("authkey", m.authKey)
	res, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("msg91 returned %d", res.StatusCode)
	}
	return nil
}

func newSMS(provider, key, template string) SMSSender {
	if provider == "msg91" {
		return msg91SMS{authKey: key, templateID: template, client: &http.Client{Timeout: 10 * time.Second}}
	}
	return consoleSMS{}
}
