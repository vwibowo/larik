package provider

import (
	"context"
	"io"
	"larik-rook/internal/telemetry"
	"net/http"
	"strconv"
	"time"
)

type activityKey struct{}
type eventKey struct{}

func WithEvents(ctx context.Context, f func()) context.Context {
	return context.WithValue(ctx, eventKey{}, f)
}
func EventActivity(ctx context.Context) {
	Activity(ctx)
	if f, ok := ctx.Value(eventKey{}).(func()); ok && f != nil {
		f()
	}
}

// WithActivity observes liveness, including SSE comments/heartbeat bytes. It
// carries no model text or reasoning. The callback must be cheap/nonblocking.
func WithActivity(ctx context.Context, f func()) context.Context {
	return context.WithValue(ctx, activityKey{}, f)
}
func Activity(ctx context.Context) {
	if f, ok := ctx.Value(activityKey{}).(func()); ok && f != nil {
		f()
	}
}

// observeHTTP is SDK middleware, not a replacement transport. This preserves
// SDK credential/redirect protections and also observes loopback/custom clients.
func observeHTTP(req *http.Request, next func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if telemetry.Enabled(req.Context()) {
		now := time.Now()
		telemetry.Record(req.Context(), "request_dispatch", now, 0, max(0, int(req.ContentLength)), nil)
	}
	res, e := next(req)
	if e == nil && res != nil && res.Body != nil {
		res.Body = &activityBody{ReadCloser: res.Body, ctx: req.Context()}
	}
	return res, e
}

type activityBody struct {
	io.ReadCloser
	ctx context.Context
}

func (b *activityBody) Read(p []byte) (int, error) {
	n, e := b.ReadCloser.Read(p)
	if n > 0 {
		Activity(b.ctx)
	}
	return n, e
}

func retryAfter(res *http.Response) time.Duration {
	if res == nil {
		return 0
	}
	v := res.Header.Get("Retry-After")
	if n, e := strconv.ParseInt(v, 10, 64); e == nil && n > 0 {
		if n > 86400 {
			n = 86400
		}
		return time.Duration(n) * time.Second
	}
	if t, e := http.ParseTime(v); e == nil {
		d := time.Until(t)
		if d > 0 {
			return min(d, 24*time.Hour)
		}
	}
	return 0
}
