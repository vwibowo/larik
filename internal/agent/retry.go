package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"regexp"
	"strings"
	"time"

	"larik/internal/provider"
	"larik/internal/telemetry"
)

// Codes that retrying cannot fix (sign-in errors-and-recovery, plus quota exhaustion).
var nonRetryable = map[string]bool{
	"subscription_sharing_usage_limit_exceeded": true, "subscription_sharing_user_not_eligible": true,
	"subscription_sharing_unsupported_capability": true, "subscription_sharing_route_not_supported": true,
	"subscription_sharing_invalid_user": true, "chatpass_v2_scope_not_authorized": true,
	"chatpass_v2_invalid_authorization_context": true, "insufficient_quota": true, "quota_exceeded": true,
	"usage_limit_reached": true, "billing_hard_limit_reached": true, "invalid_api_key": true,
	"authentication_error": true, "permission_error": true, "invalid_request_error": true,
	"context_length_exceeded": true, "model_not_found": true, "content_policy_violation": true,
}

const usageLimitCode = "subscription_sharing_usage_limit_exceeded"

// ErrContextFull means the conversation no longer fits the model's window.
var ErrContextFull = errors.New("the context no longer fits the model's window")

var contextRe = regexp.MustCompile(`(?i)context (length|window)|maximum context|prompt is too long|` +
	`input token count.*exceeds|exceeded the model's context size`)

// errorCode extracts {"error":{"code"|"type"}} or {"error":"x"} or {"code"} from an API error body.
func errorCode(body string) string {
	var d map[string]any
	if json.Unmarshal([]byte(body), &d) != nil {
		return ""
	}
	switch e := d["error"].(type) {
	case string:
		return e
	case map[string]any:
		if c, ok := e["code"].(string); ok && c != "" {
			return c
		}
		s, _ := e["type"].(string)
		return s
	}
	s, _ := d["code"].(string)
	return s
}

// errorDetail is the human message inside an API error body, cut short.
func errorDetail(body string) string {
	var d struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
	}
	if json.Unmarshal([]byte(body), &d) == nil {
		var inner struct{ Message string }
		if json.Unmarshal(d.Error, &inner) == nil && inner.Message != "" {
			return clip(inner.Message, 400)
		}
		var s string
		if json.Unmarshal(d.Error, &s) == nil && s != "" {
			return clip(s, 400)
		}
		if d.Message != "" {
			return clip(d.Message, 400)
		}
		if d.Detail != "" {
			return clip(d.Detail, 400)
		}
	}
	return clip(strings.Join(strings.Fields(body), " "), 400)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// delay is 0.2s·2^attempt with ±10% jitter, capped so a long outage does not wait for minutes between tries.
func delay(attempt int) time.Duration {
	d := 200 * time.Millisecond * time.Duration(1<<min(attempt, 8))
	d = min(d, 30*time.Second)
	return time.Duration(float64(d) * (0.9 + 0.2*rand.Float64()))
}

// verdict says whether an error is worth retrying, and why not if it is not.
func retryable(err error) bool {
	var pe *provider.Error
	if errors.As(err, &pe) {
		switch {
		case nonRetryable[errorCode(pe.Body)]:
			return false
		case pe.Status == 408 || pe.Status == 409 || pe.Status == 425 || pe.Status == 429 || pe.Status >= 500:
			return true
		case pe.Status == 200: // a gateway can fail inside the stream
			switch errorCode(pe.Body) {
			case "server_error", "overloaded_error", "rate_limit_exceeded", "api_error":
				return true
			}
		}
		return false
	}
	var ne net.Error
	return errors.As(err, &ne) || strings.Contains(err.Error(), "unexpected EOF") ||
		strings.Contains(err.Error(), "connection reset") || strings.Contains(err.Error(), "stream ended")
}

// refusedHere is a connection refused by an address on this machine: nothing listens there.
func refusedHere(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection refused") && (strings.Contains(s, "127.0.0.1") ||
		strings.Contains(s, "localhost") || strings.Contains(s, "[::1]"))
}

// call owns finite retry counts plus an elapsed retry budget. A partial response
// or delegated prompt is never replayed automatically: it may have side effects.
func (a *Agent) call(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
	a.callSeq++
	ctx = telemetry.Call(ctx, a.callSeq)
	span, started := a.traceModelStart(ctx, req), time.Now()
	resp, err := a.callAttempts(ctx, span, req, onText)
	a.traceModelEnd(ctx, span, started, resp, err)
	return resp, err
}

func (a *Agent) callAttempts(ctx context.Context, span string, req provider.Request, onText func(string)) (*provider.Response, error) {
	statusTries, connTries := 0, 0
	var retryDeadline time.Time
	for attempt := 0; ; attempt++ {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if !retryDeadline.IsZero() && !time.Now().Before(retryDeadline) {
			return nil, ErrRetryBudget
		}
		parent := ctx
		stopBudget := func() {}
		if !retryDeadline.IsZero() {
			parent, stopBudget = context.WithDeadlineCause(ctx, retryDeadline, ErrRetryBudget)
		}
		attemptCtx := telemetry.Scope(parent, a.Sess.Meta.Turn, attempt+1)
		attemptCtx, stop, _, textActivity := a.attemptContext(attemptCtx)
		a.callStage(ctx, "waiting_provider", attempt+1)
		finish := telemetry.Start(attemptCtx, "provider_attempt")
		var textSeen bool
		resp, err := a.Prov.Send(attemptCtx, req, func(s string) {
			if s != "" {
				textActivity()
				if !textSeen {
					a.callStage(ctx, "receiving_response", attempt+1)
				}
				textSeen = true
			}
			if onText != nil {
				onText(s)
			}
		})
		if err != nil && attemptCtx.Err() != nil { // a finished response stands even if the attempt ended as it arrived
			err = context.Cause(attemptCtx)
		}
		finish(err)
		stop()
		stopBudget()
		if err == nil {
			return resp, nil
		}
		a.traceAttemptError(attemptCtx, span, err)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrRequestTimeout) || errors.Is(err, ErrStreamIdle) || errors.Is(err, ErrRetryBudget) {
			return nil, err
		}
		if a.delegating() || !retryable(err) {
			return nil, err
		}
		if textSeen {
			return nil, fmt.Errorf("%w: %w", ErrPartialResponse, err)
		}
		var pe *provider.Error
		if errors.As(err, &pe) {
			statusTries++
			if statusTries > a.Cfg.RequestMaxRetries {
				return nil, err
			}
		} else {
			connTries++
			if connTries > a.Cfg.ConnectionMaxRetries || (refusedHere(err) && connTries >= 3) {
				return nil, err
			}
		}
		if retryDeadline.IsZero() && a.Cfg.RetryTimeoutS > 0 {
			retryDeadline = time.Now().Add(time.Duration(a.Cfg.RetryTimeoutS) * time.Second)
		}
		wait := delay(attempt)
		if pe != nil && pe.RetryAfter > wait {
			wait = pe.RetryAfter
		}
		if !retryDeadline.IsZero() && time.Now().Add(wait).After(retryDeadline) {
			return nil, ErrRetryBudget
		}
		a.traceEvent(attemptCtx, "retry", map[string]any{"wait_ms": ms(wait), "reason": a.FailureText(err)})
		a.callStage(ctx, "retrying", attempt+1)
		if a.Ev.Retry != nil {
			a.Ev.Retry(attempt+1, wait, a.FailureText(err))
		}
		waitDone := telemetry.Start(telemetry.Scope(ctx, a.Sess.Meta.Turn, attempt+1), "retry_wait")
		err = a.sleep(ctx, wait)
		waitDone(err)
		if err != nil {
			return nil, err
		}
	}
}

func (a *Agent) sleep(ctx context.Context, d time.Duration) error {
	if a.Sleep != nil {
		return a.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// FailureText explains a failure in words, with what to do about it.
func (a *Agent) FailureText(err error) string {
	for _, budget := range []error{ErrPartialResponse, ErrRetryBudget, ErrRequestTimeout, ErrStreamIdle} {
		if errors.Is(err, budget) {
			return budget.Error()
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "task deadline exceeded; increase task_timeout_s for an intentionally long task"
	}

	var pe *provider.Error
	if !errors.As(err, &pe) {
		s := err.Error()
		switch {
		case refusedHere(err):
			return "the connection was refused (is the service running at that address?)"
		case strings.Contains(s, "no such host"):
			return "the service's address could not be found (DNS); check the network or api_base"
		case strings.Contains(s, "deadline") || strings.Contains(s, "timeout"):
			return "the service did not answer in time"
		}
		return s
	}
	code := errorCode(pe.Body)
	switch {
	case code == usageLimitCode || code == "usage_limit_reached":
		return "Usage limit reached on your ChatGPT plan. Manage usage: https://chatgpt.com/settings/usage"
	case pe.Status == 401:
		return fmt.Sprintf("the service did not accept the credentials (HTTP 401): %s. Run `larik login` "+
			"to sign in again.", errorDetail(pe.Body))
	case pe.Status == 429:
		return "rate limited (HTTP 429): " + errorDetail(pe.Body)
	}
	return fmt.Sprintf("HTTP %d: %s", pe.Status, errorDetail(pe.Body))
}

// IsContextFull reports whether err means the context overflowed the window.
func IsContextFull(err error) bool {
	var pe *provider.Error
	if !errors.As(err, &pe) {
		return false
	}
	return errorCode(pe.Body) == "context_length_exceeded" || contextRe.MatchString(pe.Body)
}
