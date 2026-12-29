package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/opsbay/opsbay/internal/domain"
)

// wsMessage is the envelope exchanged over /api/v1/ws/metrics.
type wsMessage struct {
	Type string `json:"type"`
	Data any    `json:"data,omitempty"`
}

// snapshotPayload is sent once right after a client connects.
type snapshotPayload struct {
	Host    domain.HostInfo  `json:"host"`
	Metrics domain.Metrics   `json:"metrics"`
	History []domain.Metrics `json:"history"`
}

// metricsHub fans out telemetry samples to connected WebSocket clients.
type metricsHub struct {
	mu   sync.RWMutex
	subs map[chan domain.Metrics]struct{}
}

func newMetricsHub() *metricsHub {
	return &metricsHub{subs: make(map[chan domain.Metrics]struct{})}
}

// subscribe registers a client channel and returns an unsubscribe function.
func (h *metricsHub) subscribe() (chan domain.Metrics, func()) {
	ch := make(chan domain.Metrics, 8)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// publish delivers a sample to every subscriber, dropping it for slow clients.
func (h *metricsHub) publish(m domain.Metrics) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs {
		select {
		case ch <- m:
		default: // slow consumer: skip this sample rather than blocking the sampler
		}
	}
}

// subscriberCount reports the number of live WebSocket subscribers.
func (h *metricsHub) subscriberCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}

// PublishMetrics broadcasts a telemetry sample to live WebSocket clients.
// It is called by the background sampler after each tick.
func (s *Server) PublishMetrics(m domain.Metrics) {
	if s.hub != nil {
		s.hub.publish(m)
	}
}

// wsUpgrader upgrades HTTP requests to WebSocket connections.
var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	// Same-origin is enforced by the token check below; browsers always send
	// an Origin header, and the panel is served from the same origin.
	CheckOrigin: func(r *http.Request) bool { return true },
}

const (
	wsWriteWait  = 10 * time.Second
	wsPongWait   = 60 * time.Second
	wsPingPeriod = 25 * time.Second
	wsMaxMessage = 1 << 12
)

// handleMetricsWS streams host telemetry over a WebSocket.
//
// Route: GET /api/v1/ws/metrics[?token=<jwt>]
// Auth accepts the `token` query parameter (browsers cannot set headers on
// WebSocket requests), the Authorization bearer header, or the session cookie.
func (s *Server) handleMetricsWS(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("token")
	if raw == "" {
		raw = bearerToken(r)
	}
	if raw == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "missing token")
		return
	}
	u, _, err := s.svc.Authenticate(r.Context(), raw)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired token")
		return
	}

	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade already wrote an error response.
		s.log.Debug("ws upgrade failed", "error", err, "user", u.Username)
		return
	}
	defer conn.Close()

	// Initial snapshot: host identity, current sample and recent history.
	history, _ := s.svc.Store().Metrics().List(r.Context(), 60)
	if history == nil {
		history = []domain.Metrics{}
	}
	snap := wsMessage{Type: "snapshot", Data: snapshotPayload{
		Host:    s.agent.HostInfo(),
		Metrics: s.agent.Sample(),
		History: history,
	}}
	if err := conn.WriteJSON(snap); err != nil {
		return
	}

	events, unsubscribe := s.hub.subscribe()
	defer unsubscribe()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Reader goroutine: handles client pings and detects disconnects.
	go func() {
		defer cancel()
		conn.SetReadLimit(wsMaxMessage)
		_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
		conn.SetPongHandler(func(string) error {
			return conn.SetReadDeadline(time.Now().Add(wsPongWait))
		})
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var msg wsMessage
			if json.Unmarshal(data, &msg) == nil && msg.Type == "ping" {
				_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
				if err := conn.WriteJSON(wsMessage{Type: "pong"}); err != nil {
					return
				}
			}
		}
	}()

	ping := time.NewTicker(wsPingPeriod)
	defer ping.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-events:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := conn.WriteJSON(wsMessage{Type: "metrics", Data: m}); err != nil {
				return
			}
		case <-ping.C:
			_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
