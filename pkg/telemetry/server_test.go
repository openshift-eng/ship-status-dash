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
	t.Run("disabled", func(t *testing.T) {
		address, err := startMetricsServer(t.Context(), "", nil, nil)
		require.NoError(t, err)
		require.Nil(t, address)
	})

	t.Run("occupied address", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		defer func() { require.NoError(t, listener.Close()) }()
		err = Serve(t.Context(), listener.Addr().String(), prometheus.NewRegistry(), logrus.New())
		require.ErrorIs(t, err, syscall.EADDRINUSE)
	})

	t.Run("serves until canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		registry := prometheus.NewRegistry()
		registry.MustRegister(prometheus.NewGauge(prometheus.GaugeOpts{Name: "ship_serve_test", Help: "Metrics server test gauge."}))
		address, err := startMetricsServer(ctx, "127.0.0.1:0", registry, logrus.New())
		require.NoError(t, err)
		client := &http.Client{Timeout: time.Second}
		response, err := client.Get("http://" + address.String() + "/metrics")
		require.NoError(t, err)
		defer func() { require.NoError(t, response.Body.Close()) }()
		require.Equal(t, http.StatusOK, response.StatusCode)
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.Contains(t, string(body), "ship_serve_test 0")

		cancel()
		require.Eventually(t, func() bool {
			connection, err := net.DialTimeout("tcp", address.String(), 50*time.Millisecond)
			if err != nil {
				return true
			}
			_ = connection.Close()
			return false
		}, time.Second, 10*time.Millisecond)
	})
}
