package integration_tests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	pb "github.com/distributed-programming-2026/gateway/api/client/interceptorgrpc"
	"github.com/distributed-programming-2026/gateway/internal/gateway/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestIDReachesUpstreamAndInterceptors(t *testing.T) {
	const header = "X-Request-ID"
	const upstreamHeader = "X-Upstream-Request-ID"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Len(t, r.Header.Values(header), 1)
		w.Header().Set(upstreamHeader, r.Header.Get(header))
	}))
	defer backend.Close()

	type observation struct {
		transport string
		event     *pb.InterceptRequest
	}
	observed := make(chan observation, 8)
	processor := func(transport string) interceptorFunc {
		return func(_ context.Context, event *pb.InterceptRequest) (*pb.InterceptResponse, error) {
			observed <- observation{transport: transport, event: event}
			decision := &pb.ContinueResponse{}
			if transport == restTransport && event.GetRequestHeaders() != nil {
				decision.HeaderMutation = &pb.HeaderMutation{Remove: []string{header}}
			}
			return ok(decision), nil
		}
	}
	s := interceptedGateway(t, backend.URL, "{responseHeaders: true}", "", []string{restTransport, grpcTransport}, processor(restTransport), processor(grpcTransport))
	seen := make(map[string]bool)
	for _, tc := range []struct {
		name    string
		headers http.Header
		wantID  string
	}{
		{name: "provided", headers: http.Header{"x-request-id": {"client-42"}, "Connection": {header}}, wantID: "client-42"},
		{name: "missing"},
		{name: "empty", headers: http.Header{header: {""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, headers, _ := request(t, s, http.MethodGet, "/", "", tc.headers)
			require.Equal(t, http.StatusOK, status)
			id := headers.Get(upstreamHeader)
			require.NotEmpty(t, id)
			if tc.wantID != "" {
				assert.Equal(t, tc.wantID, id)
			}
			assert.False(t, seen[id], "request ID %q was already used", id)
			seen[id] = true

			wantCalls := []struct{ transport, phase string }{
				{restTransport, config.RequestHeaders},
				{grpcTransport, config.RequestHeaders},
				{restTransport, config.ResponseHeaders},
				{grpcTransport, config.ResponseHeaders},
			}
			require.Len(t, observed, len(wantCalls))
			for _, want := range wantCalls {
				call := <-observed
				assert.Equal(t, want.transport, call.transport)
				assert.Equal(t, want.phase, eventPhase(call.event))
				assert.Equal(t, id, call.event.GetContext().GetRequestId())
				assert.Equal(t, id, getHeader(call.event.GetContext().GetRequest().GetHeaders(), header))
			}
		})
	}
}
