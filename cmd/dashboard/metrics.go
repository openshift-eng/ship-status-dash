package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/felixge/httpsnoop"
	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	dashboardMetricsNamespace string = "ship_status_dashboard"

	reportPersisted  string = "persisted"
	reportSkipped    string = "skipped"
	reportFailed     string = "failed"
	methodOther      string = "other"
	statusClassOther string = "other"
	routePreflight   string = "preflight"
)

type dashboardMetrics struct {
	requests      *prometheus.CounterVec
	requestTime   *prometheus.HistogramVec
	reportEntries *prometheus.CounterVec
}

func newDashboardMetrics(registry *prometheus.Registry) *dashboardMetrics {
	labels := []string{"route", "method", "status_class"}
	metrics := &dashboardMetrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: dashboardMetricsNamespace, Name: "http_requests_total", Help: "API requests by route template, method and HTTP status class."}, labels),
		requestTime: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: dashboardMetricsNamespace, Name: "http_request_duration_seconds", Help: "API request duration.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}}, labels),
		reportEntries: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: dashboardMetricsNamespace, Name: "report_entries_total", Help: "Validated report entries by persistence outcome."}, []string{"outcome"}),
	}
	registry.MustRegister(metrics.requests, metrics.requestTime, metrics.reportEntries)
	for _, outcome := range []string{reportPersisted, reportSkipped, reportFailed} {
		metrics.reportEntries.WithLabelValues(outcome)
	}
	return metrics
}

type requestRouteKey struct{}

func captureRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if label, ok := req.Context().Value(requestRouteKey{}).(*string); ok {
			if route := mux.CurrentRoute(req); route != nil {
				if template, err := route.GetPathTemplate(); err == nil && strings.HasPrefix(template, "/api/") {
					*label = template
				}
			}
		}
		next.ServeHTTP(w, req)
	})
}

func (m *dashboardMetrics) instrumentAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasPrefix(req.URL.Path, "/api/") && req.URL.Path != "/api" {
			next.ServeHTTP(w, req)
			return
		}
		route := "unmatched"
		if req.Method == http.MethodOptions && req.Header.Get("Origin") != "" && req.Header.Get("Access-Control-Request-Method") != "" {
			route = routePreflight
		}
		result := httpsnoop.CaptureMetrics(next, w, req.WithContext(context.WithValue(req.Context(), requestRouteKey{}, &route)))
		method := req.Method
		switch method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		default:
			method = methodOther
		}
		class := statusClassOther
		if result.Code >= 100 && result.Code <= 599 {
			class = strconv.Itoa(result.Code/100) + "xx"
		}
		m.requests.WithLabelValues(route, method, class).Inc()
		m.requestTime.WithLabelValues(route, method, class).Observe(result.Duration.Seconds())
	})
}
