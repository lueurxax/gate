package push_test

import (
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
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/push"
)

const phoneToken = "f00dfeedf00dfeed"

// apple is Apple's server as far as gate can tell. It accepts everything
// until the test changes its mood.
type apple struct {
	server *httptest.Server

	mu       sync.Mutex
	status   int
	reason   string
	requests []request
}

type request struct {
	method, host, path, body string
	version                  int
	header                   http.Header
}

func newApple(t *testing.T) *apple {
	t.Helper()
	a := &apple{status: http.StatusOK}
	a.server = httptest.NewUnstartedServer(a)
	a.server.EnableHTTP2 = true
	a.server.StartTLS()
	t.Cleanup(a.server.Close)
	return a
}

func (a *apple) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, request{r.Method, r.Host, r.URL.Path, string(body), r.ProtoMajor, r.Header})
	w.WriteHeader(a.status)
	if a.status != http.StatusOK {
		_ = json.NewEncoder(w).Encode(map[string]string{"reason": a.reason})
	}
}

// RoundTrip brings requests for the real Apple here. The Host stays.
func (a *apple) RoundTrip(r *http.Request) (*http.Response, error) {
	address, err := url.Parse(a.server.URL)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.URL.Host = address.Host
	return a.server.Client().Transport.RoundTrip(r)
}

func (a *apple) answers(status int, reason string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status, a.reason = status, reason
}

// received returns the requests since the last call.
func (a *apple) received() []request {
	a.mu.Lock()
	defer a.mu.Unlock()
	got := a.requests
	a.requests = nil
	return got
}

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func newKey(t *testing.T) (*ecdsa.PublicKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return &key.PublicKey, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func newAPNs(t *testing.T, change func(*push.APNsConfig)) *push.APNs {
	t.Helper()
	c := push.APNsConfig{KeyID: "KEY7731", TeamID: "TEAM7731", Topic: "com.example.gate", Environment: "production"}
	_, c.Key = newKey(t)
	change(&c)
	sender, err := push.NewAPNs(c)
	if err != nil {
		t.Fatal(err)
	}
	return sender
}

func TestAPNsRequest(t *testing.T) {
	t.Parallel()
	server := newApple(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	message := uuid.New()
	for _, c := range []struct {
		environment, service, host string
		push                       core.Push
		collapse, body             string
	}{
		{
			"production", "apns", "api.push.apple.com:2197",
			core.Push{Token: phoneToken, MessageID: message}, message.String(),
			`{"aps":{"alert":{"body":"New message to approve"},"sound":"default","mutable-content":1},"message_id":"` + message.String() + `"}`,
		},
		{
			"sandbox", "apns-sandbox", "api.sandbox.push.apple.com:2197",
			core.Push{Token: phoneToken, LoginAt: now}, "login",
			`{"aps":{"alert":{"title":"New login","body":"Someone signed in as you on another phone. If it wasn't you, tell the person who runs the server right away."},"sound":"default"}}`,
		},
	} {
		sender := newAPNs(t, func(o *push.APNsConfig) {
			o.Environment, o.Transport, o.Now = c.environment, server, func() time.Time { return now }
		})
		if got := sender.Service(); got != c.service {
			t.Errorf("%s: the service is %q, want %q", c.environment, got, c.service)
		}
		if err := sender.Send(t.Context(), c.push); err != nil {
			t.Fatalf("%s: %v", c.environment, err)
		}
		got := server.received()[0]
		if got.version != 2 || got.method != "POST" || got.host != c.host || got.path != "/3/device/"+phoneToken {
			t.Errorf("%s: HTTP/%d %s %s%s", c.environment, got.version, got.method, got.host, got.path)
		}
		headers := map[string]string{}
		for name := range got.header {
			if strings.HasPrefix(name, "Apns-") {
				headers[name] = got.header.Get(name)
			}
		}
		if want := map[string]string{
			"Apns-Topic": "com.example.gate", "Apns-Push-Type": "alert", "Apns-Priority": "10",
			"Apns-Collapse-Id": c.collapse, "Apns-Expiration": "1800878400", // in 30 days
		}; !maps.Equal(headers, want) {
			t.Errorf("%s: headers %v, want %v", c.environment, headers, want)
		}
		if !sameJSON(got.body, c.body) {
			t.Errorf("%s: body\n%s, want\n%s", c.environment, got.body, c.body)
		}
	}
}

func TestAPNsTokenIsReused(t *testing.T) {
	t.Parallel()
	server := newApple(t)
	began := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	now := began
	var public *ecdsa.PublicKey
	sender := newAPNs(t, func(c *push.APNsConfig) {
		c.Transport, c.Now = server, func() time.Time { return now }
		public, c.Key = newKey(t)
	})
	bearer := func(issued time.Time) string {
		t.Helper()
		if err := sender.Send(t.Context(), core.Push{Token: phoneToken}); err != nil {
			t.Fatal(err)
		}
		token, ok := strings.CutPrefix(server.received()[0].header.Get("Authorization"), "bearer ")
		parts := strings.Split(token, ".")
		if !ok || len(parts) != 3 {
			t.Fatalf("not a bearer token: %q", token)
		}
		decode := func(part string) []byte {
			b, err := base64.RawURLEncoding.DecodeString(part)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		if head := string(decode(parts[0])); !sameJSON(head, `{"alg":"ES256","kid":"KEY7731"}`) {
			t.Errorf("header %s", head)
		}
		if claims, want := string(decode(parts[1])), fmt.Sprintf(`{"iss":"TEAM7731","iat":%d}`, issued.Unix()); !sameJSON(claims, want) {
			t.Errorf("claims %s, want %s", claims, want)
		}
		hash, signature := sha256.Sum256([]byte(parts[0]+"."+parts[1])), decode(parts[2])
		if len(signature) != 64 || !ecdsa.Verify(public, hash[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
			t.Error("the signature is wrong")
		}
		return token
	}

	// Apple takes no token older than an hour and refuses those who change it
	// more often than every 20 minutes.
	first := bearer(began)
	now = began.Add(39 * time.Minute)
	if bearer(began) != first {
		t.Error("a new token after 39 minutes")
	}
	now = began.Add(41 * time.Minute)
	if second, third := bearer(now), bearer(now); second != third {
		t.Error("two new tokens after 41 minutes")
	}
}

func sameJSON(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

func TestSilentAppleIsGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sender := newAPNs(t, func(c *push.APNsConfig) {
			c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				select {
				case <-r.Context().Done():
					return nil, r.Context().Err()
				case <-time.After(time.Hour):
					return nil, errors.New("nobody has stopped the request")
				}
			})
		})
		began := time.Now()
		err := sender.Send(t.Context(), core.Push{Token: phoneToken})
		if took := time.Since(began); err == nil || took != 10*time.Second {
			t.Errorf("%v after %s, want an error after 10 seconds", err, took)
		}
	})
}

// net/http puts the address of a request into its errors, and the token of the
// phone is a part of it.
func TestErrorsHidePhoneToken(t *testing.T) {
	t.Parallel()
	broken := errors.New("no route to host")
	down := newAPNs(t, func(c *push.APNsConfig) {
		c.Transport = roundTrip(func(*http.Request) (*http.Response, error) { return nil, broken })
	})
	if err := down.Send(t.Context(), core.Push{Token: phoneToken}); !errors.Is(err, broken) || strings.Contains(err.Error(), phoneToken) {
		t.Errorf("no connection: %v", err)
	}
	server := newApple(t)
	sender := newAPNs(t, func(c *push.APNsConfig) { c.Transport = server })
	for status, reason := range map[int]string{410: "Unregistered", 403: "InvalidProviderToken"} {
		server.answers(status, reason)
		if err := sender.Send(t.Context(), core.Push{Token: phoneToken}); err == nil || !strings.Contains(err.Error(), reason) || strings.Contains(err.Error(), phoneToken) {
			t.Errorf("%d %s: %v", status, reason, err)
		}
	}
}

func TestAPNsSettingsAreChecked(t *testing.T) {
	t.Parallel()
	_, key := newKey(t)
	good := push.APNsConfig{Key: key, KeyID: "K", TeamID: "T", Topic: "com.example.gate", Environment: "sandbox"}
	if _, err := push.NewAPNs(good); err != nil {
		t.Fatal(err)
	}
	other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(other)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*push.APNsConfig){
		"half a key":    func(c *push.APNsConfig) { c.Key = key[:len(key)/2] },
		"broken inside": func(c *push.APNsConfig) { c.Key = strings.Replace(key, "\nMIG", "\nAAA", 1) },
		"another curve": func(c *push.APNsConfig) {
			c.Key = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
		},
		"no such place":    func(c *push.APNsConfig) { c.Environment = "development" },
		"a file, not text": func(c *push.APNsConfig) { c.Key = "AuthKey_SECRET.p8" },
	} {
		c := good
		change(&c)
		_, err := push.NewAPNs(c)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		for line := range strings.Lines(c.Key) {
			if line = strings.TrimSpace(line); line != "" && strings.Contains(err.Error(), line) {
				t.Errorf("%s: the error shows the key: %v", name, err)
			}
		}
	}
}
