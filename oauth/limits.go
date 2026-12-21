package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/parser"
)

// The registered client has a ten-field burst with one field refilled per
// second. Serialize the actual exchanges so each sees the last quota headers.
type fieldBudget struct {
	busy      chan struct{}
	available int
	updated   time.Time
}

func newBudget() *fieldBudget {
	return &fieldBudget{busy: make(chan struct{}, 1), available: hardcoverBatchLimit, updated: time.Now()}
}

func fieldCount(payload []byte) (int, error) {
	var body struct{ Query string }
	if err := json.Unmarshal(payload, &body); err != nil {
		return 0, err
	}
	doc, err := parser.Parse(parser.ParseParams{Source: body.Query})
	if err != nil {
		return 0, errors.New("invalid catalog query")
	}
	n := 0
	for _, d := range doc.Definitions {
		if op, ok := d.(*ast.OperationDefinition); ok {
			n += len(op.SelectionSet.Selections)
		}
	}
	if n < 1 || n > hardcoverBatchLimit {
		return 0, errors.New("invalid Hardcover batch size")
	}
	return n, nil
}

func waitQuota(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (b *fieldBudget) send(req *http.Request, transport http.RoundTripper) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	cost, err := fieldCount(body)
	if err != nil {
		return nil, err
	}
	ctx := req.Context()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case b.busy <- struct{}{}:
	}
	defer func() { <-b.busy }()
	for attempt := 0; ; attempt++ {
		if err := waitQuota(ctx, time.Until(b.updated.Add(time.Duration(cost-b.available)*time.Second))); err != nil {
			return nil, err
		}
		b.available = min(hardcoverBatchLimit, b.available+int(time.Since(b.updated)/time.Second)) - cost
		b.updated = time.Now()
		retry := req.Clone(ctx)
		retry.Body = io.NopCloser(bytes.NewReader(body))
		resp, err := transport.RoundTrip(retry)
		if err != nil {
			return nil, err
		}
		if remaining, e := strconv.Atoi(resp.Header.Get("X-RateLimit-Remaining")); e == nil && remaining >= 0 {
			b.available = min(hardcoverBatchLimit, remaining)
			b.updated = time.Now()
		}
		if resp.StatusCode != 429 || attempt > 0 || resp.Header.Get("X-RateLimit-Daily-Remaining") == "0" {
			return resp, nil
		}
		delay, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		if delay > 30 {
			return resp, nil
		}
		resp.Body.Close()
		b.available = 0
		b.updated = time.Now()
		if err := waitQuota(ctx, time.Second*time.Duration(max(1, delay))); err != nil {
			return nil, err
		}
	}
}
