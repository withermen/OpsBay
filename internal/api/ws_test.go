package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/opsbay/opsbay/internal/auth"
	"github.com/opsbay/opsbay/internal/config"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
	"github.com/opsbay/opsbay/internal/service"
	"github.com/opsbay/opsbay/internal/sysagent"
)

// liveEnv spins up a real HTTP test server so WebSocket upgrades work.
type liveEnv struct {
	url   string
	token string
	srv   *Server
	svc   *service.Service
}

func newLiveEnv(t *testing.T) *liveEnv {
	t.Helper()
	cfg := config.Config{
		Addr:          "127.0.0.1:0",
		Version:       config.Version,
		JWTSecret:     "test-secret",
		TokenTTL:      time.Hour,
		AdminUsername: "admin",
		AdminPassword: "opsbay",
		WebDir:        "testdata/noweb",
	}
	store := repository.NewMemoryStore()
	tokens := auth.NewTokenIssuer(cfg.JWTSecret, cfg.TokenTTL)
	svc := service.New(store, tokens)
	if err := svc.EnsureAdmin(context.Background(), cfg.AdminUsername, cfg.AdminPassword); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := NewServer(cfg, svc, sysagent.New(), log)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	res, err := svc.Login(context.Background(), "admin", "opsbay", "127.0.0.1")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	return &liveEnv{url: ts.URL, token: res.Token, srv: srv, svc: svc}
}

func (e *liveEnv) wsURL(path string) string {
	return "ws" + strings.TrimPrefix(e.url, "http") + path
}

func TestMetricsWebSocketSnapshotAndStream(t *testing.T) {
	env := newLiveEnv(t)

	// Seed a couple of history samples so the snapshot is non-empty.
	for i := 0; i < 3; i++ {
		m := domain.Metrics{CPUPercent: float64(i), MemTotalBytes: 100, Timestamp: time.Now().UTC()}
		if err := env.svc.Store().Metrics().Create(context.Background(), &m); err != nil {
			t.Fatalf("seed metrics: %v", err)
		}
	}

	conn, resp, err := websocket.DefaultDialer.Dial(env.wsURL("/api/v1/ws/metrics?token="+env.token), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("expected 101, got %d", resp.StatusCode)
	}

	// First message must be the snapshot.
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var snap struct {
		Type string `json:"type"`
		Data struct {
			Host    domain.HostInfo  `json:"host"`
			Metrics domain.Metrics   `json:"metrics"`
			History []domain.Metrics `json:"history"`
		} `json:"data"`
	}
	if err := conn.ReadJSON(&snap); err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if snap.Type != "snapshot" {
		t.Fatalf("expected snapshot, got %q", snap.Type)
	}
	if len(snap.Data.History) != 3 {
		t.Fatalf("expected 3 history points, got %d", len(snap.Data.History))
	}
	if snap.Data.Host.Hostname == "" {
		t.Fatal("expected host hostname in snapshot")
	}

	// Publishing a sample must reach the subscriber.
	if got := env.srv.hub.subscriberCount(); got != 1 {
		t.Fatalf("expected 1 subscriber, got %d", got)
	}
	env.srv.PublishMetrics(domain.Metrics{CPUPercent: 42.5, Timestamp: time.Now().UTC()})

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var tick struct {
		Type string         `json:"type"`
		Data domain.Metrics `json:"data"`
	}
	if err := conn.ReadJSON(&tick); err != nil {
		t.Fatalf("read metrics tick: %v", err)
	}
	if tick.Type != "metrics" {
		t.Fatalf("expected metrics, got %q", tick.Type)
	}
	if tick.Data.CPUPercent != 42.5 {
		t.Fatalf("expected cpu 42.5, got %v", tick.Data.CPUPercent)
	}

	// Ping/pong round trip.
	if err := conn.WriteJSON(map[string]string{"type": "ping"}); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var pong struct {
		Type string `json:"type"`
	}
	if err := conn.ReadJSON(&pong); err != nil {
		t.Fatalf("read pong: %v", err)
	}
	if pong.Type != "pong" {
		t.Fatalf("expected pong, got %q", pong.Type)
	}

	// Closing the client must release the subscription.
	_ = conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if env.srv.hub.subscriberCount() == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("subscriber was not released after close (still %d)", env.srv.hub.subscriberCount())
}

func TestMetricsWebSocketRejectsBadToken(t *testing.T) {
	env := newLiveEnv(t)

	_, resp, err := websocket.DefaultDialer.Dial(env.wsURL("/api/v1/ws/metrics?token=nope"), nil)
	if err == nil {
		t.Fatal("expected dial to fail with an invalid token")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("expected 401, got %d", code)
	}

	// No token at all.
	_, resp2, err2 := websocket.DefaultDialer.Dial(env.wsURL("/api/v1/ws/metrics"), nil)
	if err2 == nil {
		t.Fatal("expected dial to fail without a token")
	}
	if resp2 == nil || resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing token")
	}
}

func TestListProcessesEndpoint(t *testing.T) {
	env := newLiveEnv(t)

	req, err := http.NewRequest(http.MethodGet, env.url+"/api/v1/processes?limit=5&sort=pid&q=", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.StatusCode)
	}

	var body struct {
		Items []domain.Process `json:"items"`
		Total int              `json:"total"`
		Host  domain.HostInfo  `json:"host"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) > 5 {
		t.Fatalf("limit not honoured: got %d items", len(body.Items))
	}
	if body.Total < len(body.Items) {
		t.Fatalf("total (%d) < items (%d)", body.Total, len(body.Items))
	}
	for _, p := range body.Items {
		if p.PID <= 0 || p.Name == "" {
			t.Fatalf("invalid process entry: %+v", p)
		}
	}
	if body.Host.Hostname == "" {
		t.Fatal("expected host info in response")
	}

	// Unauthenticated requests are rejected.
	anon, err := http.Get(env.url + "/api/v1/processes")
	if err != nil {
		t.Fatalf("anon request: %v", err)
	}
	defer anon.Body.Close()
	if anon.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", anon.StatusCode)
	}
}
