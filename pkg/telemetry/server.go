package telemetry

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
)

// Serve starts an HTTP metrics listener that stops when ctx is canceled.
// An empty address disables the listener; otherwise registry and log are required.
// Validation and bind errors are returned synchronously.
func Serve(ctx context.Context, address string, registry *prometheus.Registry, log *logrus.Logger) error {
	_, err := startMetricsServer(ctx, address, registry, log)
	return err
}

func startMetricsServer(ctx context.Context, address string, registry *prometheus.Registry, log *logrus.Logger) (net.Addr, error) {
	if address == "" {
		return nil, nil
	}
	if registry == nil {
		return nil, errors.New("metrics registry is required")
	}
	if log == nil {
		return nil, errors.New("metrics logger is required")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: metricsHandler(registry), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		if err := server.Close(); err != nil {
			log.WithError(err).Error("Failed to close metrics listener")
		}
	}()
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.WithError(err).Error("Metrics listener stopped")
		}
	}()
	return listener.Addr(), nil
}

func metricsHandler(registry *prometheus.Registry) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(prometheus.Gatherers{registry, prometheus.DefaultGatherer}, promhttp.HandlerOpts{}))
	return mux
}
