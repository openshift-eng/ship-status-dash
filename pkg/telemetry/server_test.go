package telemetry

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetricsHandler(t *testing.T) {
	registry := prometheus.NewRegistry()
	registry.MustRegister(prometheus.NewGauge(prometheus.GaugeOpts{Name: "ship_listener_test", Help: "Listener test gauge."}))
	handler := metricsHandler(registry)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/metrics", http.StatusOK},
		{http.MethodGet, "/api/status", http.StatusNotFound},
		{http.MethodPost, "/metrics", http.StatusMethodNotAllowed},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
			require.Equal(t, tc.status, recorder.Code)
			if tc.status == http.StatusOK {
				require.Contains(t, recorder.Body.String(), "ship_listener_test 0")
				require.Contains(t, recorder.Body.String(), "go_goroutines")
				require.Contains(t, recorder.Body.String(), "process_start_time_seconds")
			}
		})
	}
}

func TestServe(t *testing.T) {
	for _, tc := range []struct {
		name, wantError      string
		occupied, noRegistry bool
		noLogger             bool
	}{
		{name: "disabled", noRegistry: true, noLogger: true},
		{name: "occupied address", occupied: true},
		{name: "missing registry", occupied: true, noRegistry: true, wantError: "metrics registry is required"},
		{name: "missing logger", occupied: true, noLogger: true, wantError: "metrics logger is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var address string
			if tc.occupied {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, listener.Close()) })
				address = listener.Addr().String()
			}
			registry := prometheus.NewRegistry()
			log := logrus.New()
			if tc.noRegistry {
				registry = nil
			}
			if tc.noLogger {
				log = nil
			}

			err := Serve(t.Context(), address, registry, log)
			switch {
			case tc.wantError != "":
				require.ErrorContains(t, err, tc.wantError)
			case tc.occupied:
				require.ErrorIs(t, err, syscall.EADDRINUSE)
			default:
				require.NoError(t, err)
			}
		})
	}
}

func TestStartMetricsServerStopsOnCancellation(t *testing.T) {
	registry := prometheus.NewRegistry()
	registry.MustRegister(prometheus.NewGauge(prometheus.GaugeOpts{Name: "ship_serve_test", Help: "Metrics server test gauge."}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	bound, err := startMetricsServer(ctx, "127.0.0.1:0", registry, logrus.New())
	require.NoError(t, err)
	require.NotNil(t, bound)
	client := &http.Client{Timeout: time.Second}
	t.Cleanup(client.CloseIdleConnections)
	response, err := client.Get("http://" + bound.String() + "/metrics")
	require.NoError(t, err)
	defer func() { require.NoError(t, response.Body.Close()) }()
	require.Equal(t, http.StatusOK, response.StatusCode)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "ship_serve_test 0")

	cancel()
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		connection, err := net.DialTimeout("tcp", bound.String(), 50*time.Millisecond)
		if err == nil {
			require.NoError(collect, connection.Close())
		}
		require.ErrorIs(collect, err, syscall.ECONNREFUSED)
	}, time.Second, 10*time.Millisecond)
}
