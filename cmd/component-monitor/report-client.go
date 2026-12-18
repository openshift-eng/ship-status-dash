package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"ship-status-dash/pkg/types"
)

// ReportClient is a REST client for communicating with the dashboard API.
type ReportClient struct {
	baseURL    string
	name       string
	authToken  string
	httpClient *http.Client
	metrics    *monitorMetrics
}

// NewReportClient creates a new ReportClient with the specified base URL.
func NewReportClient(baseURL, name, authToken string, metrics *monitorMetrics) *ReportClient {
	return &ReportClient{
		baseURL:   baseURL,
		name:      name,
		authToken: authToken,
		metrics:   metrics,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// generateReportRequest creates a component monitor report request from the given results.
func (c *ReportClient) generateReportRequest(results []types.ComponentMonitorReportComponentStatus) types.ComponentMonitorReportRequest {
	return types.ComponentMonitorReportRequest{
		ComponentMonitor: c.name,
		Statuses:         results,
	}
}

// SendReport sends a component monitor report to the dashboard API.
func (c *ReportClient) SendReport(results []types.ComponentMonitorReportComponentStatus) error {
	url := c.baseURL + "/api/component-monitor/report"

	req := c.generateReportRequest(results)

	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(body))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.authToken)

	start := time.Now()
	outcome := postTransportError
	if c.metrics != nil {
		defer func() {
			c.metrics.posts.WithLabelValues(outcome).Inc()
			c.metrics.postDuration.WithLabelValues(outcome).Observe(time.Since(start).Seconds())
		}()
	}
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		outcome = postHTTPRejected
		bodyBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("unexpected status code: %d, failed to read response body: %w", resp.StatusCode, err)
		}
		return fmt.Errorf("unexpected status code: %d, response: %s", resp.StatusCode, string(bodyBytes))
	}

	outcome = postAccepted
	return nil
}

// PrintReport outputs the component monitor report as JSON to stdout.
func (c *ReportClient) PrintReport(results []types.ComponentMonitorReportComponentStatus) error {
	req := c.generateReportRequest(results)

	body, err := json.MarshalIndent(req, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	_, err = os.Stdout.Write(body)
	if err != nil {
		return fmt.Errorf("failed to write to stdout: %w", err)
	}

	return nil
}
