package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/zaphosting/zapx-go/zapx"
)

func TestErrorTextAddsBlockingReasons(t *testing.T) {
	err := &zapx.Error{StatusCode: 409, Code: "order_blocked", Message: "Order blocked",
		Details: []byte(`{"blockingReasons":[{"code":"INVALID_VSERVER_TEMPLATE","message":"configuration.templateId is unknown"}]}`)}
	got := errorText(err)
	if !strings.Contains(got, "INVALID_VSERVER_TEMPLATE") || !strings.Contains(got, "templateId is unknown") {
		t.Fatalf("blocking reason missing: %q", got)
	}
	if got := errorText(fmt.Errorf("wait: %w", context.DeadlineExceeded)); !strings.Contains(got, "timeouts") {
		t.Fatalf("timeout hint missing: %q", got)
	}
	if got := errorText(errors.New("plain")); got != "plain" {
		t.Fatalf("plain error changed: %q", got)
	}
	if got := errorText(&zapx.Error{StatusCode: 404, Code: "backup_not_found", Message: "Backup not found", Details: []byte("null")}); strings.Contains(got, "Details") {
		t.Fatalf("null details printed: %q", got)
	}
}
