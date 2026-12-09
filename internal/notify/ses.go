package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type SESConfig struct {
	Region          string // e.g. us-east-1
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string // optional STS session token
	From            string
	Endpoint        string // optional override for tests (default https://email.<region>.amazonaws.com)
	HTTPClient      *http.Client
	Now             func() time.Time
}

// SESv2Sender delivers transactional emails through the AWS SES v2 HTTP API
// (POST /v2/email/outbound-emails) using pure-Go AWS Signature Version 4.
type SESv2Sender struct {
	cfg SESConfig
}

func NewSESv2Sender(cfg SESConfig) (*SESv2Sender, error) {
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, errors.New("aws ses access key id and secret access key required")
	}
	if cfg.From == "" {
		return nil, errors.New("ses from address required")
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = fmt.Sprintf("https://email.%s.amazonaws.com", cfg.Region)
	}
	cfg.Endpoint = strings.TrimRight(cfg.Endpoint, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	return &SESv2Sender{cfg: cfg}, nil
}

func (s *SESv2Sender) Name() string { return "ses" }

func (s *SESv2Sender) Send(ctx context.Context, msg Message) error {
	from := msg.From
	if from == "" {
		from = s.cfg.From
	}
	rawMIME := buildRawMIME(from, msg)

	payload := map[string]any{
		"FromEmailAddress": from,
		"Destination": map[string]any{
			"ToAddresses": []string{msg.To},
		},
		"Content": map[string]any{
			"Raw": map[string]string{
				"Data": base64.StdEncoding.EncodeToString(rawMIME),
			},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	targetURL := s.cfg.Endpoint + "/v2/email/outbound-emails"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	signAWSV4(req, bodyBytes, s.cfg.AccessKeyID, s.cfg.SecretAccessKey, s.cfg.SessionToken, s.cfg.Region, "ses", s.cfg.Now().UTC())

	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("aws ses HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

func buildRawMIME(from string, msg Message) []byte {
	const mixedBoundary = "visical-mixed-boundary-9f3a"
	const altBoundary = "visical-alt-boundary-4c1b"

	var b bytes.Buffer
	line := func(s string) {
		b.WriteString(s)
		b.WriteString("\r\n")
	}
	cleanHeader := func(s string) string {
		s = strings.ReplaceAll(s, "\r", "")
		s = strings.ReplaceAll(s, "\n", "")
		return s
	}

	line("From: " + cleanHeader(from))
	line("To: " + cleanHeader(msg.To))
	if msg.ReplyTo != "" {
		line("Reply-To: " + cleanHeader(msg.ReplyTo))
	}
	line("Subject: " + cleanHeader(msg.Subject))
	line("MIME-Version: 1.0")
	line(`Content-Type: multipart/mixed; boundary="` + mixedBoundary + `"`)
	line("")

	// Alternative text + HTML body
	line("--" + mixedBoundary)
	line(`Content-Type: multipart/alternative; boundary="` + altBoundary + `"`)
	line("")

	line("--" + altBoundary)
	line(`Content-Type: text/plain; charset="UTF-8"`)
	line("Content-Transfer-Encoding: 8bit")
	line("")
	b.WriteString(msg.Text)
	line("")

	if msg.HTML != "" {
		line("--" + altBoundary)
		line(`Content-Type: text/html; charset="UTF-8"`)
		line("Content-Transfer-Encoding: 8bit")
		line("")
		b.WriteString(msg.HTML)
		line("")
	}
	line("--" + altBoundary + "--")

	// Attachments (such as invite.ics)
	for _, att := range msg.Attachments {
		ct := att.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		line("--" + mixedBoundary)
		line(fmt.Sprintf(`Content-Type: %s; name="%s"`, cleanHeader(ct), cleanHeader(att.Filename)))
		line(fmt.Sprintf(`Content-Disposition: attachment; filename="%s"`, cleanHeader(att.Filename)))
		line("Content-Transfer-Encoding: base64")
		line("")
		encoded := base64.StdEncoding.EncodeToString(att.Content)
		for i := 0; i < len(encoded); i += 76 {
			end := i + 76
			if end > len(encoded) {
				end = len(encoded)
			}
			line(encoded[i:end])
		}
	}
	line("--" + mixedBoundary + "--")
	return b.Bytes()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func signAWSV4(req *http.Request, body []byte, accessKey, secretKey, sessionToken, region, service string, now time.Time) {
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(body)

	u, _ := url.Parse(req.URL.String())
	host := u.Host
	req.Host = host
	req.Header.Set("Host", host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if sessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", sessionToken)
	}

	canonicalURI := u.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}

	var signedHeaders string
	var canonicalHeaders string
	if sessionToken != "" {
		signedHeaders = "content-type;host;x-amz-content-sha256;x-amz-date;x-amz-security-token"
		canonicalHeaders = fmt.Sprintf(
			"content-type:%s\nhost:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\nx-amz-security-token:%s\n",
			req.Header.Get("Content-Type"), host, payloadHash, amzDate, sessionToken,
		)
	} else {
		signedHeaders = "content-type;host;x-amz-content-sha256;x-amz-date"
		canonicalHeaders = fmt.Sprintf(
			"content-type:%s\nhost:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n",
			req.Header.Get("Content-Type"), host, payloadHash, amzDate,
		)
	}

	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		u.RawQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, credentialScope, signedHeaders, signature,
	)
	req.Header.Set("Authorization", authHeader)
}
