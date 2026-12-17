package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/zaphosting/zapx-go/zapx"
)

func parseDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d < 500*time.Millisecond {
		return 0, fmt.Errorf("must be at least 500ms, got %s", s)
	}
	return d, nil
}

// clientFrom extracts the API client from provider data.
func clientFrom(data any, diags *diag.Diagnostics) *zapx.Client {
	if data == nil {
		return nil
	}
	c, ok := data.(*zapx.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *zapx.Client, got %T", data))
		return nil
	}
	return c
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	if zapx.IsNotFound(err) {
		return true
	}
	var e *zapx.Error
	if errors.As(err, &e) && e.StatusCode == 404 {
		return true
	}
	return false
}

func strOrNull(p *string) types.String {
	if p == nil || *p == "" {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

func strOrNullV(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

func intOrNull(p *int) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*p))
}

func apiError(diags *diag.Diagnostics, summary string, err error) {
	diags.AddError(summary, errorText(err))
}

// errorText is err.Error() plus the blocking reasons (or raw details) of an
// API error, so a refusal like `order_blocked` says why.
func errorText(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return err.Error() + ": the timeout of this resource ran out before ZapX finished. The operation may still be " +
			"running in ZapX; the next plan shows the result. Raise `timeouts` on the resource to wait longer."
	}
	e, ok := zapx.AsError(err)
	if !ok {
		return err.Error()
	}
	msg := e.Error()
	if rs := e.BlockingReasons(); len(rs) > 0 {
		parts := make([]string, 0, len(rs))
		for _, r := range rs {
			parts = append(parts, r.String())
		}
		return msg + "\nBlocking reasons: " + strings.Join(parts, "; ")
	}
	if len(e.Details) > 0 && string(e.Details) != "null" {
		return msg + "\nDetails: " + string(e.Details)
	}
	return msg
}

func itoa(i int) string { return fmt.Sprint(i) }
