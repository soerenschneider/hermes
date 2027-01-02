package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/soerenschneider/hermes/internal/notification"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// a payload as sent by Alertmanager v0.28, one firing and one resolved alert
const alertmanagerPayload = `{
  "receiver": "hermes",
  "status": "firing",
  "alerts": [
    {
      "status": "firing",
      "labels": {"alertname": "HighLatency", "instance": "api-1:8080", "job": "api", "severity": "critical"},
      "annotations": {"summary": "p99 latency above 2s", "description": "api-1 p99 latency is 3.1s"},
      "startsAt": "2027-01-02T10:00:00Z",
      "endsAt": "0001-01-01T00:00:00Z",
      "generatorURL": "http://prometheus:9090/graph?g0.expr=latency",
      "fingerprint": "a1b2c3"
    },
    {
      "status": "resolved",
      "labels": {"alertname": "HighLatency", "instance": "api-2:8080", "job": "api", "severity": "critical"},
      "annotations": {"summary": "p99 latency above 2s"},
      "startsAt": "2027-01-02T09:00:00Z",
      "endsAt": "2027-01-02T10:05:00Z",
      "generatorURL": "http://prometheus:9090/graph?g0.expr=latency",
      "fingerprint": "d4e5f6"
    }
  ],
  "groupLabels": {"alertname": "HighLatency", "job": "api"},
  "commonLabels": {"alertname": "HighLatency", "job": "api", "severity": "critical"},
  "commonAnnotations": {"summary": "p99 latency above 2s"},
  "externalURL": "http://alertmanager:9093",
  "version": "4",
  "groupKey": "{}:{alertname=\"HighLatency\", job=\"api\"}",
  "truncatedAlerts": 0
}`

type recordingDispatcher struct {
	err      error
	received []domain.NotificationRequest
}

func (d *recordingDispatcher) Accept(n domain.NotificationRequest, _ string) error {
	d.received = append(d.received, n)
	return d.err
}

func postAlerts(t *testing.T, d *recordingDispatcher, path, body string) int {
	t.Helper()
	s := &HttpServer{dispatcher: d}
	handler, err := s.getOpenApiHandler()
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code
}

func TestAlertmanagerWebhook(t *testing.T) {
	d := &recordingDispatcher{}
	require.Equal(t, http.StatusOK, postAlerts(t, d, "/webhooks/alertmanager/telegram,email", alertmanagerPayload))
	require.Len(t, d.received, 1)

	got := d.received[0]
	assert.Equal(t, "telegram,email", got.ServiceId)
	assert.Equal(t, "[FIRING:1] HighLatency api", got.Subject)
	assert.Equal(t, `[FIRING] HighLatency
p99 latency above 2s
api-1 p99 latency is 3.1s
instance=api-1:8080 job=api severity=critical
http://prometheus:9090/graph?g0.expr=latency

[RESOLVED] HighLatency
p99 latency above 2s
instance=api-2:8080 job=api severity=critical
http://prometheus:9090/graph?g0.expr=latency`, got.Message)
}

func TestAlertmanagerWebhook_Status(t *testing.T) {
	tests := []struct {
		name string
		err  error
		body string
		want int
	}{
		{name: "unknown service", err: notification.ErrServiceNotFound, body: alertmanagerPayload, want: http.StatusBadRequest},
		{name: "shutting down, sender retries", err: notification.ErrShuttingDown, body: alertmanagerPayload, want: http.StatusServiceUnavailable},
		{name: "no alerts", body: `{"status": "firing", "alerts": []}`, want: http.StatusBadRequest},
		{name: "invalid status", body: `{"status": "burning", "alerts": [{"status": "firing", "labels": {}}]}`, want: http.StatusBadRequest},
		{name: "not json", body: `firing`, want: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, postAlerts(t, &recordingDispatcher{err: tt.err}, "/webhooks/alertmanager/svc", tt.body))
		})
	}
}

func TestFormatAlerts(t *testing.T) {
	subject, message := formatAlerts(AlertmanagerWebhook{
		Status:          "resolved",
		CommonLabels:    KV{"alertname": "DiskFull"},
		TruncatedAlerts: 3,
		Alerts:          []Alert{{Status: "resolved", Labels: KV{"alertname": "DiskFull"}}},
	})
	assert.Equal(t, "[RESOLVED] DiskFull", subject, "falls back to the common alertname without group labels")
	assert.Equal(t, "[RESOLVED] DiskFull\n\n3 more alerts not shown", message)

	subject, _ = formatAlerts(AlertmanagerWebhook{
		Status:          "firing",
		TruncatedAlerts: 2,
		Alerts:          []Alert{{Status: "firing", Labels: KV{}}},
	})
	assert.Equal(t, "[FIRING:3] alerts", subject, "truncated alerts count as firing")
}

func TestSendNotification_ShuttingDown(t *testing.T) {
	code := postAlerts(t, &recordingDispatcher{err: notification.ErrShuttingDown}, "/notify", `{"service_id":"svc","subject":"s","message":"m"}`)
	assert.Equal(t, http.StatusServiceUnavailable, code)
}
