package pool

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"
)

// droppingVoiceServer readies the first connection and drops its TCP socket
// without a close frame once dropNow is closed, which the client reads as close
// code 1006. Later connections are answered with Resumed only when resumes is
// true; otherwise they are accepted and never answered. The counter it returns
// is the number of connections accepted.
func droppingVoiceServer(t *testing.T, resumes bool, dropNow <-chan struct{}) (*httptest.Server, *atomic.Int32) {
	t.Helper()

	var connections atomic.Int32
	upgrader := websocket.Upgrader{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		if connections.Add(1) == 1 {
			if err := conn.WriteJSON(map[string]any{"op": voice.OpcodeResumed}); err != nil {
				return
			}
			select {
			case <-dropNow:
			case <-r.Context().Done():
			}
			_ = conn.NetConn().Close()
			return
		}
		if resumes {
			if err := conn.WriteJSON(map[string]any{"op": voice.OpcodeResumed}); err != nil {
				return
			}
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &connections
}

// Production, 2026-12-09: a speaker's voice socket closed with 1006, disgo
// reopened it, and the voice server never answered. The bot sat silent for
// 30 s until Discord reported it out of voice and the rejoin ran. A reopen that
// does not come back within the deadline must be reported as lost, so the bot
// is rejoined then; one that resumes in time must not be.
// Real network: disgo's gateway is driven against a local websocket server.
func TestVoiceLostWhenReopenNeverAnswers(t *testing.T) {
	t.Parallel()

	const resumeDeadline = 300 * time.Millisecond

	cases := []struct {
		name     string
		botID    snowflake.ID
		resumes  bool
		wantLost bool
	}{
		{name: "reopen never answered", botID: 861, resumes: false, wantLost: true},
		{name: "reopen resumed", botID: 864, resumes: true, wantLost: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			guildID, channelID := tc.botID+1, tc.botID+2

			dropNow := make(chan struct{})
			srv, connections := droppingVoiceServer(t, tc.resumes, dropNow)
			vm := newVoiceManager(tc.botID, sessionOf(&epochSession{preparing: make(chan struct{})}), withDialer(trustingDialer(srv)))
			conn := openVoiceConn(t, vm, srv, guildID, tc.botID, channelID)
			t.Cleanup(conn.Gateway().Close)

			lost := make(chan struct{}, 4)
			OnVoiceLost(conn, resumeDeadline, func() { lost <- struct{}{} })

			close(dropNow)
			if !eventually(5*time.Second, func() bool { return connections.Load() == 2 }) {
				t.Fatalf("disgo opened %d connection(s) after the drop, want 2 (one reopen)", connections.Load())
			}

			if !tc.wantLost {
				select {
				case <-lost:
					t.Fatal("reported lost although the reopen resumed")
				case <-time.After(3 * resumeDeadline):
				}
				return
			}
			select {
			case <-lost:
			case <-time.After(10 * resumeDeadline):
				t.Fatalf("not reported lost %v after a 1006 close whose reopen never answered; the bot stays silent until Discord drops the session", 10*resumeDeadline)
			}
			select {
			case <-lost:
				t.Fatal("reported lost twice for one close")
			case <-time.After(3 * resumeDeadline):
			}
		})
	}
}
