package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/lueurxax/gate/internal/core"
)

const (
	answerWithin  = 10 * time.Second
	keepFor       = 30 * 24 * time.Hour // for a phone that is off; messages live as long
	tokenLifetime = 40 * time.Minute    // Apple takes 20 to 60 minutes
)

type APNsConfig struct {
	Key         string // what the file AuthKey_ID.p8 contains
	KeyID       string
	TeamID      string
	Topic       string // the bundle ID of the app
	Environment string // production or sandbox

	Now       func() time.Time  // time.Now by default
	Transport http.RoundTripper // HTTP/2 to Apple by default, a test replaces it
}

// APNs sends notifications to iPhones. One goroutine at a time may use it.
type APNs struct {
	config        APNsConfig
	service, url  string
	key           *ecdsa.PrivateKey
	client        *http.Client
	authorization string // made with key
	issued        time.Time
}

func NewAPNs(c APNsConfig) (*APNs, error) {
	a := &APNs{config: c}
	switch c.Environment {
	case "production":
		a.service, a.url = "apns", "https://api.push.apple.com:2197/3/device/"
	case "sandbox":
		a.service, a.url = "apns-sandbox", "https://api.sandbox.push.apple.com:2197/3/device/"
	default:
		return nil, fmt.Errorf("the environment must be production or sandbox, not %q", c.Environment)
	}
	// The error of the parser may quote the key.
	block, _ := pem.Decode([]byte(c.Key))
	if block == nil {
		return nil, errBadKey
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errBadKey
	}
	var ok bool
	if a.key, ok = parsed.(*ecdsa.PrivateKey); !ok || a.key.Curve != elliptic.P256() {
		return nil, errBadKey
	}
	if a.config.Now == nil {
		a.config.Now = time.Now
	}
	if c.Transport == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		// A connection may die without a word. An idle one is closed before the
		// next try after a failure, so that this try makes a new one.
		transport.IdleConnTimeout = afterFailure - 10*time.Second
		c.Transport = transport
	}
	a.client = &http.Client{Transport: c.Transport, Timeout: answerWithin}
	return a, nil
}

var errBadKey = errors.New("the key must be the whole text of the file AuthKey_ID.p8 from Apple")

// Service is different for the two environments of Apple: neither takes the
// tokens of the other.
func (a *APNs) Service() string { return a.service }

type payload struct {
	APS struct {
		Alert          alert  `json:"alert"`
		Sound          string `json:"sound"`
		MutableContent int    `json:"mutable-content,omitempty"` // the app replaces the text on the phone
	} `json:"aps"`
	MessageID string `json:"message_id,omitempty"`
}

type alert struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body"`
}

// Send tells Apple only the ID of a message. The phone gets the rest from gate.
func (a *APNs) Send(ctx context.Context, p core.Push) error {
	var body payload
	body.APS.Sound = "default"
	collapse := "login"
	if p.LoginAt.IsZero() {
		collapse = p.MessageID.String()
		body.MessageID = collapse
		body.APS.Alert.Body = "New message to approve"
		body.APS.MutableContent = 1
	} else {
		body.APS.Alert = alert{"New login", "Someone signed in as you on another phone. If it wasn't you, tell the person who runs the server right away."}
	}
	content, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url+p.Token, bytes.NewReader(content))
	if err != nil {
		return err
	}
	now := a.config.Now()
	if err := a.authorize(now); err != nil {
		return err
	}
	for name, value := range map[string]string{
		"Authorization":    a.authorization,
		"Apns-Topic":       a.config.Topic,
		"Apns-Push-Type":   "alert",
		"Apns-Priority":    "10",
		"Apns-Expiration":  strconv.FormatInt(now.Add(keepFor).Unix(), 10),
		"Apns-Collapse-Id": collapse, // a repeat replaces the notification on the phone
	} {
		req.Header.Set(name, value)
	}

	res, err := a.client.Do(req)
	if wrapped, ok := errors.AsType[*url.Error](err); ok {
		return wrapped.Err // without the address, which has the token of the phone in it
	}
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusOK {
		return nil
	}
	var answer struct{ Reason string }
	_ = json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&answer) // the status alone says enough
	refused := RefusedError{res.StatusCode, answer.Reason}
	if refused.Status == http.StatusGone || refused.Reason == "BadDeviceToken" || refused.Reason == "DeviceTokenNotForTopic" {
		return fmt.Errorf("%w: %w", ErrDeadToken, refused)
	}
	return refused
}

// authorize signs a new JWT when the old one is about to expire.
func (a *APNs) authorize(now time.Time) error {
	if a.authorization != "" && now.Sub(a.issued) < tokenLifetime {
		return nil
	}
	encode := base64.RawURLEncoding.EncodeToString
	head, err := json.Marshal(map[string]string{"alg": "ES256", "kid": a.config.KeyID})
	if err != nil {
		return err
	}
	claims, err := json.Marshal(map[string]any{"iss": a.config.TeamID, "iat": now.Unix()})
	if err != nil {
		return err
	}
	token := encode(head) + "." + encode(claims)
	hash := sha256.Sum256([]byte(token))
	r, s, err := ecdsa.Sign(rand.Reader, a.key, hash[:])
	if err != nil {
		return err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	a.authorization, a.issued = "bearer "+token+"."+encode(signature), now
	return nil
}
