package services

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
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	cintrixTokenMargin     = 5 * time.Minute
	cintrixAPITimeout      = 20 * time.Second
	cintrixDownloadTimeout = 60 * time.Second
	cintrixMaxJSON         = 25 << 20

	cintrixAttachmentPath = "/api/v1/email/attachments/"
)

var (
	ErrCintrixEmailNotConfigured = errors.New("cintrix is not configured")
	ErrCintrixFileTooLarge       = errors.New("attachment is larger than allowed")
)

// CintrixError: Status is 0 when Cintrix was unreachable.
type CintrixError struct {
	Status int
	Code   string // e.g. "NOT_ASSIGNED"; may be empty
	Err    error
}

func (e *CintrixError) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("cintrix unreachable: %v", e.Err)
	}
	return fmt.Sprintf("cintrix returned %d %s", e.Status, e.Code)
}

func (e *CintrixError) Unwrap() error { return e.Err }

type EmailAgent struct {
	UserID uuid.UUID
	Email  string
	Name   string
}

type cintrixToken struct {
	value   string
	agentID int64
	expires time.Time
}

type CintrixEmailClient struct {
	baseURL   string
	keyID     string
	keySecret string
	http      *http.Client

	mu     sync.Mutex
	tokens map[string]cintrixToken
}

func NewCintrixEmailClient(baseURL, keyID, keySecret string) *CintrixEmailClient {
	return &CintrixEmailClient{
		baseURL:   strings.TrimRight(baseURL, "/"),
		keyID:     keyID,
		keySecret: keySecret,
		tokens:    map[string]cintrixToken{},
		http: &http.Client{
			// A redirect would leak the agent's token.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *CintrixEmailClient) AgentID(ctx context.Context, agent EmailAgent) (int64, error) {
	t, err := c.token(ctx, agent)
	if err != nil {
		return 0, err
	}
	return t.agentID, nil
}

func (c *CintrixEmailClient) token(ctx context.Context, agent EmailAgent) (cintrixToken, error) {
	if c.baseURL == "" || c.keyID == "" || c.keySecret == "" {
		return cintrixToken{}, ErrCintrixEmailNotConfigured
	}
	key := strings.ToLower(agent.Email)
	c.mu.Lock()
	t, ok := c.tokens[key]
	c.mu.Unlock()
	if ok && time.Now().Before(t.expires) {
		return t, nil
	}

	body, err := json.Marshal(map[string]string{"email": agent.Email, "name": agent.Name})
	if err != nil {
		return cintrixToken{}, err
	}
	mac := hmac.New(sha256.New, []byte(c.keySecret))
	mac.Write(body)
	raw, err := c.send(ctx, http.MethodPost, "/api/v1/cti/widget-token", body, func(h http.Header) {
		h.Set("X-Api-Key", c.keyID)
		h.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
	})
	if err != nil {
		return cintrixToken{}, err
	}
	var out struct {
		Token     string `json:"token"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Token == "" {
		return cintrixToken{}, &CintrixError{Status: http.StatusOK, Code: "INVALID_RESPONSE", Err: err}
	}
	t = cintrixToken{
		value:   out.Token,
		agentID: agentIDFromToken(out.Token),
		expires: time.Now().Add(time.Duration(out.ExpiresIn)*time.Second - cintrixTokenMargin),
	}
	c.mu.Lock()
	c.tokens[key] = t
	c.mu.Unlock()
	return t, nil
}

func (c *CintrixEmailClient) dropToken(agent EmailAgent, value string) {
	key := strings.ToLower(agent.Email)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tokens[key].value == value {
		delete(c.tokens, key)
	}
}

// Signature not checked: the token comes straight from Cintrix.
func agentIDFromToken(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return 0
	}
	var claims struct {
		UserID json.Number `json:"user_id"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return 0
	}
	id, _ := claims.UserID.Int64()
	return id
}

// Call retries once with a new token on 401.
func (c *CintrixEmailClient) Call(ctx context.Context, agent EmailAgent, method, path string, body interface{}) (json.RawMessage, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	for attempt := 0; ; attempt++ {
		t, err := c.token(ctx, agent)
		if err != nil {
			return nil, err
		}
		raw, err := c.send(ctx, method, "/api/v1"+path, payload, func(h http.Header) {
			h.Set("Authorization", "Bearer "+t.value)
		})
		var ce *CintrixError
		if attempt == 0 && errors.As(err, &ce) && ce.Status == http.StatusUnauthorized {
			c.dropToken(agent, t.value)
			continue
		}
		return raw, err
	}
}

func (c *CintrixEmailClient) send(ctx context.Context, method, path string, body []byte, auth func(http.Header)) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, cintrixAPITimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	auth(req.Header)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &CintrixError{Err: err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, cintrixMaxJSON+1))
	if err != nil {
		return nil, &CintrixError{Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &CintrixError{Status: resp.StatusCode, Code: cintrixErrorCode(raw)}
	}
	if len(raw) > cintrixMaxJSON || !json.Valid(raw) {
		return nil, &CintrixError{Status: resp.StatusCode, Code: "INVALID_RESPONSE"}
	}
	return raw, nil
}

// detail can also be text or a list.
func cintrixErrorCode(raw []byte) string {
	var e struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	var d struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(e.Detail, &d)
	return d.Code
}

// Download uses only the link's path, never its host.
func (c *CintrixEmailClient) Download(ctx context.Context, agent EmailAgent, attachmentID, maxBytes int64) ([]byte, error) {
	raw, err := c.Call(ctx, agent, http.MethodGet, fmt.Sprintf("/email/attachments/%d/link", attachmentID), nil)
	if err != nil {
		return nil, err
	}
	var link struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &link); err != nil {
		return nil, err
	}
	u, err := url.Parse(link.URL)
	if err != nil || !strings.HasPrefix(u.Path, cintrixAttachmentPath) || strings.Contains(u.Path, "..") {
		return nil, &CintrixError{Status: http.StatusOK, Code: "INVALID_LINK"}
	}

	ctx, cancel := context.WithTimeout(ctx, cintrixDownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+u.EscapedPath()+"?"+u.RawQuery, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &CintrixError{Err: errors.New("attachment download failed")} // err holds the signed link
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &CintrixError{Status: resp.StatusCode, Code: "DOWNLOAD_FAILED"}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, &CintrixError{Err: errors.New("attachment download interrupted")}
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrCintrixFileTooLarge
	}
	return data, nil
}
