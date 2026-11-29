package pool

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// gatewayCloses returns gdc.voice.gateway.close.total by region/code/reconnect.
func gatewayCloses(t *testing.T, reader *sdkmetric.ManualReader) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	got := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			if md.Name != "gdc.voice.gateway.close.total" {
				continue
			}
			for _, dp := range md.Data.(metricdata.Sum[int64]).DataPoints {
				region, _ := dp.Attributes.Value("region")
				code, _ := dp.Attributes.Value("code")
				reconnect, _ := dp.Attributes.Value("reconnect")
				got[fmt.Sprintf("%s/%s/%t", region.AsString(), code.AsString(), reconnect.AsBool())] += dp.Value
			}
		}
	}
	return got
}

// Every voice websocket close Discord sends is counted with its code, because
// the code is the only thing that tells a member disconnecting a bot (4014)
// from Discord dropping its session; a bot rejoin looks the same either way.
// Real network: disgo's gateway is driven against a local websocket server.
func TestVoiceGatewayCloseIsCountedByCode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		code            int
		botID           snowflake.ID
		want            string
		wantConnections int32
	}{
		{name: "disconnected", code: voice.GatewayCloseEventCodeDisconnected.Code, botID: 921, want: "c-fra/4014/false", wantConnections: 1},
		{name: "voice server crashed, disgo reopens", code: voice.GatewayCloseEventCodeVoiceServerCrash.Code, botID: 924, want: "c-fra/4015/true", wantConnections: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			guildID, channelID := tc.botID+1, tc.botID+2

			reader := latencyMetrics(t, guildID, tc.botID)
			closeNow := make(chan struct{})
			srv, connections := closingVoiceServer(t, tc.code, closeNow)
			conn := openLatencyConn(t, srv, guildID, tc.botID, channelID)
			t.Cleanup(conn.Gateway().Close)

			close(closeNow)

			var got map[string]int64
			if !eventually(5*time.Second, func() bool {
				got = gatewayCloses(t, reader)
				return got[tc.want] == 1 && connections.Load() == tc.wantConnections
			}) {
				t.Fatalf("closes = %v after %d connection(s), want {%s:1} after %d", got, connections.Load(), tc.want, tc.wantConnections)
			}
			if len(got) != 1 {
				t.Errorf("closes = %v, want only %s", got, tc.want)
			}
		})
	}
}
