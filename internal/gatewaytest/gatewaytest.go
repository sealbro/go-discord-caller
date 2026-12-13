// Package gatewaytest is a fake Discord gateway for tests of how a client
// behaves when its connection keeps failing.
package gatewaytest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const (
	opDispatch       = 0
	opHeartbeat      = 1
	opIdentify       = 2
	opResume         = 6
	opInvalidSession = 9
	opHello          = 10
	opHeartbeatAck   = 11
)

const (
	heartbeatIntervalMillis = 41250
	invalidateAfter         = 500 * time.Millisecond
	identifiesWanted        = 4
	identifiesDeadline      = 40 * time.Second
	requiredGrowth          = 2
)

type frame struct {
	Op int             `json:"op"`
	T  string          `json:"t,omitempty"`
	S  int             `json:"s,omitempty"`
	D  json.RawMessage `json:"d"`
}

// IdentifyingGateway accepts every IDENTIFY with READY and then invalidates the
// session, so a client that reconnects at once is identified over and over. It
// returns the gateway URL and a channel receiving each IDENTIFY's arrival time.
func IdentifyingGateway(t testing.TB) (wsURL string, identifies <-chan time.Time) {
	t.Helper()
	arrivals := make(chan time.Time, 64)
	upgrader := websocket.Upgrader{}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		send := func(f frame) bool { return conn.WriteJSON(f) == nil }
		if !send(frame{Op: opHello, D: json.RawMessage(fmt.Sprintf(`{"heartbeat_interval":%d}`, heartbeatIntervalMillis))}) {
			return
		}
		for {
			var in frame
			if err := conn.ReadJSON(&in); err != nil {
				return
			}
			switch in.Op {
			case opHeartbeat:
				if !send(frame{Op: opHeartbeatAck}) {
					return
				}
			case opIdentify:
				arrivals <- time.Now()
				ready := `{"v":10,"user":{"id":"1","username":"bot","bot":true},"guilds":[],` +
					`"session_id":"s","resume_gateway_url":"` + strings.Replace(srv.URL, "http", "ws", 1) + `",` +
					`"application":{"id":"1","flags":0}}`
				if !send(frame{Op: opDispatch, T: "READY", S: 1, D: json.RawMessage(ready)}) {
					return
				}
				time.Sleep(invalidateAfter)
				if !send(frame{Op: opInvalidSession, D: json.RawMessage(`false`)}) {
					return
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return strings.Replace(srv.URL, "http", "ws", 1), arrivals
}

// RequireGrowingGaps fails unless the gaps between consecutive IDENTIFYs grow:
// the last gap of the first few must be at least twice the first.
func RequireGrowingGaps(t testing.TB, identifies <-chan time.Time) {
	t.Helper()
	var arrived []time.Time
	deadline := time.After(identifiesDeadline)
	for len(arrived) < identifiesWanted {
		select {
		case at := <-identifies:
			arrived = append(arrived, at)
		case <-deadline:
			t.Fatalf("gateway was identified only %d times in %v, want %d", len(arrived), identifiesDeadline, identifiesWanted)
		}
	}

	firstGap := arrived[1].Sub(arrived[0])
	lastGap := arrived[identifiesWanted-1].Sub(arrived[identifiesWanted-2])
	if lastGap < requiredGrowth*firstGap {
		t.Fatalf("reconnect backoff must grow while the session keeps being invalidated: "+
			"gap between IDENTIFY 1 and 2 was %v, between IDENTIFY %d and %d was %v",
			firstGap.Round(10*time.Millisecond), identifiesWanted-1, identifiesWanted, lastGap.Round(10*time.Millisecond))
	}
}

// Outage is a fake gateway that can go down like Discord's did on 2026-12-12:
// live connections drop and every new handshake is refused with 503. While up,
// it answers IDENTIFY with READY and keeps the connection open. RESUME gets
// RESUMED, or an invalid session when the gateway was built not resumable.
type Outage struct {
	srv       *httptest.Server
	resumable bool
	mu        sync.Mutex
	down      bool
	conns     map[*websocket.Conn]struct{}
	dials     int
}

// OutageGateway starts an Outage gateway that is up.
func OutageGateway(t testing.TB, resumable bool) *Outage {
	t.Helper()
	o := &Outage{resumable: resumable, conns: make(map[*websocket.Conn]struct{})}
	upgrader := websocket.Upgrader{}
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		o.dials++
		down := o.down
		o.mu.Unlock()
		if down {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		o.mu.Lock()
		o.conns[conn] = struct{}{}
		o.mu.Unlock()
		defer func() {
			o.mu.Lock()
			delete(o.conns, conn)
			o.mu.Unlock()
			_ = conn.Close()
		}()
		o.serve(conn)
	}))
	t.Cleanup(o.srv.Close)
	return o
}

func (o *Outage) serve(conn *websocket.Conn) {
	send := func(f frame) bool { return conn.WriteJSON(f) == nil }
	if !send(frame{Op: opHello, D: json.RawMessage(fmt.Sprintf(`{"heartbeat_interval":%d}`, heartbeatIntervalMillis))}) {
		return
	}
	for {
		var in frame
		if err := conn.ReadJSON(&in); err != nil {
			return
		}
		var out frame
		switch in.Op {
		case opHeartbeat:
			out = frame{Op: opHeartbeatAck}
		case opIdentify:
			ready := `{"v":10,"user":{"id":"1","username":"bot","bot":true},"guilds":[],` +
				`"session_id":"s","resume_gateway_url":"` + o.URL() + `",` +
				`"application":{"id":"1","flags":0}}`
			out = frame{Op: opDispatch, T: "READY", S: 1, D: json.RawMessage(ready)}
		case opResume:
			out = frame{Op: opDispatch, T: "RESUMED", S: 2, D: json.RawMessage(`{}`)}
			if !o.resumable {
				out = frame{Op: opInvalidSession, D: json.RawMessage(`false`)}
			}
		default:
			continue
		}
		if !send(out) {
			return
		}
	}
}

// URL is the gateway's websocket URL.
func (o *Outage) URL() string { return strings.Replace(o.srv.URL, "http", "ws", 1) }

// Down drops every live connection and refuses new ones until Up.
func (o *Outage) Down() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.down = true
	for conn := range o.conns {
		_ = conn.NetConn().Close()
	}
}

// Up accepts connections again.
func (o *Outage) Up() {
	o.mu.Lock()
	o.down = false
	o.mu.Unlock()
}

// Dials counts every connection attempt, refused ones included.
func (o *Outage) Dials() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dials
}

// Live counts the connections that are open now.
func (o *Outage) Live() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.conns)
}
