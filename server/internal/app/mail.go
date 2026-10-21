package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"
)

// Mailer sends the one-time codes used by "Forgot PIN". Both providers are plain HTTPS APIs, so they
// work on hosts that block SMTP ports (Render's free plan does).
type Mailer interface {
	SendCode(ctx context.Context, to, code string) error
}

// consoleMail writes the code to the server log. Local testing only (needs DEV_MODE).
type consoleMail struct{}

func (consoleMail) SendCode(_ context.Context, to, code string) error {
	slog.Warn("DEV EMAIL CODE (never in production)", "to", to, "code", code)
	return nil
}

type apiMail struct {
	provider, key, from string
	client              *http.Client
}

func codeMail(code string) (subject, text, html string) {
	subject = "Your NeighborDoor code: " + code
	text = "Your NeighborDoor code is " + code + ".\n\nIt works for 10 minutes. Use it only on the NeighborDoor website to set a new PIN.\n" +
		"If you didn't ask for it, someone may know your login. Ignore this email and keep your Google account safe."
	html = `<div style="font-family:Arial,sans-serif;max-width:420px;margin:auto;padding:24px;color:#14201a">
<p style="font-size:20px;font-weight:bold;margin:0 0 16px">NeighborDoor</p>
<p>Your code to set a new PIN:</p>
<p style="font-size:32px;font-weight:bold;letter-spacing:6px;margin:12px 0;color:#1d7a4c">` + code + `</p>
<p style="color:#5b675f;font-size:14px">It works for 10 minutes. Never share it with anyone, not even with someone saying they are from NeighborDoor.</p>
<p style="color:#5b675f;font-size:13px">Didn't ask for this? Ignore this email.</p></div>`
	return
}

func (m apiMail) SendCode(ctx context.Context, to, code string) error {
	subject, text, html := codeMail(code)
	var url string
	var body any
	hdr := map[string]string{}
	switch m.provider {
	case "resend":
		url = "https://api.resend.com/emails"
		hdr["Authorization"] = "Bearer " + m.key
		body = map[string]any{"from": m.from, "to": []string{to}, "subject": subject, "text": text, "html": html}
	case "brevo":
		url = "https://api.brevo.com/v3/smtp/email"
		hdr["api-key"] = m.key
		name, addr := "NeighborDoor", m.from
		if a, err := mail.ParseAddress(m.from); err == nil {
			addr = a.Address
			if a.Name != "" {
				name = a.Name
			}
		}
		body = map[string]any{"sender": map[string]string{"name": name, "email": addr}, "to": []map[string]string{{"email": to}},
			"subject": subject, "textContent": text, "htmlContent": html}
	default:
		return fmt.Errorf("unknown email provider %q", m.provider)
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		slog.Warn("email send failed", "provider", m.provider, "status", res.StatusCode, "body", strings.TrimSpace(string(msg)))
		return fmt.Errorf("%s returned %d", m.provider, res.StatusCode)
	}
	return nil
}

func newMailer(provider, key, from string) Mailer {
	switch provider {
	case "console":
		return consoleMail{}
	case "resend", "brevo":
		return apiMail{provider: provider, key: key, from: from, client: &http.Client{Timeout: 10 * time.Second}}
	}
	return nil
}

// maskEmail shows enough to recognise the address: k*******9@gmail.com
func maskEmail(e string) string {
	at := strings.LastIndexByte(e, '@')
	if at < 1 {
		return ""
	}
	name := e[:at]
	if len(name) <= 2 {
		return name[:1] + "*" + e[at:]
	}
	return name[:1] + strings.Repeat("*", min(len(name)-2, 8)) + name[len(name)-1:] + e[at:]
}
