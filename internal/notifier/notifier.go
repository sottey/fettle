package notifier

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/sottey/fettle/internal/checker"
)

type WebhookPayload struct {
	Title     string               `json:"title"`
	Message   string               `json:"message"`
	Status    checker.Status       `json:"status"`
	Name      string               `json:"service_name"`
	Target    string               `json:"target"`
	Timestamp time.Time            `json:"timestamp"`
	Detail    checker.CheckResult `json:"detail"`
}

func Notify(url string, result checker.CheckResult, isRecovery bool) error {
	title := fmt.Sprintf("Fettle Alert: %s is %s", result.Name, result.Status)
	if isRecovery {
		title = fmt.Sprintf("Fettle Recovery: %s is OK", result.Name)
	}

	payload := WebhookPayload{
		Title:     title,
		Message:   result.Message,
		Status:    result.Status,
		Name:      result.Name,
		Target:    result.Target,
		Timestamp: time.Now(),
		Detail:    result,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	resp, err := http.Post(url, "application/json", bytes.NewBuffer(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}

	return nil
}
