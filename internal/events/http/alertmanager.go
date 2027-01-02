package http

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/soerenschneider/hermes/internal/metrics"
	"github.com/soerenschneider/hermes/internal/validation"
)

const (
	eventSourceAlertmanager = "alertmanager"
	statusFiring            = "firing"
)

func (s *HttpServer) ReceiveAlertmanagerWebhook(_ context.Context, request ReceiveAlertmanagerWebhookRequestObject) (ReceiveAlertmanagerWebhookResponseObject, error) {
	if request.Body == nil {
		return ReceiveAlertmanagerWebhook400JSONResponse{BadRequestJSONResponse{Error: "empty body"}}, nil
	}

	if err := validation.Validate(request.Body); err != nil {
		metrics.NotificationValidationErrors.WithLabelValues(eventSourceAlertmanager).Inc()
		return ReceiveAlertmanagerWebhook400JSONResponse{BadRequestJSONResponse{Error: "validation error"}}, nil
	}

	subject, message := formatAlerts(*request.Body)
	msg := domain.NotificationRequest{
		ServiceId: request.ServiceId,
		Subject:   subject,
		Message:   message,
	}

	status, text := acceptStatus(s.dispatcher.Accept(msg, eventSourceAlertmanager))
	switch status {
	case statusAccepted:
		metrics.AcceptedNotifications.WithLabelValues(eventSourceAlertmanager).Inc()
		return ReceiveAlertmanagerWebhook200Response{}, nil
	case statusBadRequest:
		return ReceiveAlertmanagerWebhook400JSONResponse{BadRequestJSONResponse{Error: text}}, nil
	case statusUnavailable:
		return ReceiveAlertmanagerWebhook503JSONResponse{UnavailableJSONResponse{Error: text}}, nil
	case statusInternalError:
		return ReceiveAlertmanagerWebhook500JSONResponse{InternalErrorJSONResponse{Error: text}}, nil
	}
	return nil, fmt.Errorf("unexpected accept result %d", status)
}

// formatAlerts renders a webhook payload as one notification, similar to Alertmanager's
// default templates: "[FIRING:2] HighLatency api" and one paragraph per alert.
func formatAlerts(payload AlertmanagerWebhook) (subject, message string) {
	status := strings.ToUpper(payload.Status)
	if payload.Status == statusFiring {
		firing := 0
		for _, alert := range payload.Alerts {
			if alert.Status == statusFiring {
				firing++
			}
		}
		status = fmt.Sprintf("%s:%d", status, firing+payload.TruncatedAlerts)
	}
	subject = fmt.Sprintf("[%s] %s", status, groupName(payload))

	paragraphs := make([]string, 0, len(payload.Alerts)+1)
	for _, alert := range payload.Alerts {
		paragraphs = append(paragraphs, formatAlert(alert))
	}
	if payload.TruncatedAlerts > 0 {
		paragraphs = append(paragraphs, fmt.Sprintf("%d more alerts not shown", payload.TruncatedAlerts))
	}

	return subject, strings.Join(paragraphs, "\n\n")
}

func groupName(payload AlertmanagerWebhook) string {
	if len(payload.GroupLabels) > 0 {
		values := make([]string, 0, len(payload.GroupLabels))
		for _, key := range slices.Sorted(maps.Keys(payload.GroupLabels)) {
			values = append(values, payload.GroupLabels[key])
		}
		return strings.Join(values, " ")
	}

	if name, ok := payload.CommonLabels["alertname"]; ok {
		return name
	}
	return "alerts"
}

func formatAlert(alert Alert) string {
	name := alert.Labels["alertname"]
	if name == "" {
		name = "alert"
	}

	lines := []string{fmt.Sprintf("[%s] %s", strings.ToUpper(alert.Status), name)}
	for _, key := range []string{"summary", "description"} {
		if text := strings.TrimSpace(alert.Annotations[key]); text != "" {
			lines = append(lines, text)
		}
	}

	labels := make([]string, 0, len(alert.Labels))
	for _, key := range slices.Sorted(maps.Keys(alert.Labels)) {
		if key != "alertname" {
			labels = append(labels, key+"="+alert.Labels[key])
		}
	}
	if len(labels) > 0 {
		lines = append(lines, strings.Join(labels, " "))
	}

	if alert.GeneratorURL != "" {
		lines = append(lines, alert.GeneratorURL)
	}

	return strings.Join(lines, "\n")
}
