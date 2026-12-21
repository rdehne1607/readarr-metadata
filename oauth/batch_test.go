package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blampe/rreading-glasses/hardcover"
	"github.com/blampe/rreading-glasses/internal"
	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/parser"
)

// Exercise the real upstream queue and count aliases in the emitted requests.
func TestSearchBurst(t *testing.T) {
	var total atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		doc, err := parser.Parse(parser.ParseParams{Source: body.Query})
		if err != nil {
			t.Error(err)
			return
		}
		data := map[string]any{}
		for _, def := range doc.Definitions {
			if op, ok := def.(*ast.OperationDefinition); ok {
				for _, sel := range op.SelectionSet.Selections {
					data[sel.(*ast.Field).Alias.Value] = nil
				}
			}
		}
		if len(data) > 10 || len(data) == 0 {
			t.Errorf("unexpected batch size %d", len(data))
		}
		total.Add(int32(len(data)))
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()
	client, err := internal.NewBatchedGraphQLClient(server.URL, server.Client(), 100*time.Millisecond, hardcoverBatchLimit, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for id := 1; id <= 25; id++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := hardcover.GetWork(context.Background(), client, int64(id)); err != nil {
				t.Error(err)
			}
		}(id)
	}
	wg.Wait()
	if total.Load() != 25 {
		t.Fatalf("sent %d of 25 fields", total.Load())
	}
}

type mockExchange func(*http.Request) (*http.Response, error)

func (f mockExchange) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQuota(t *testing.T) {
	const query = `{"query":"query Catalog { a:books { id title } b:editions { id } }"}`
	if n, err := fieldCount([]byte(query)); err != nil || n != 2 {
		t.Fatalf("count %d %v", n, err)
	}
	tooMany := `{"query":"query Catalog { ` + strings.Repeat("books { id } ", 11) + ` }"}`
	if _, err := fieldCount([]byte(tooMany)); err == nil {
		t.Fatal("accepted excessive burst")
	}
	budget := newBudget()
	transport := mockExchange(func(r *http.Request) (*http.Response, error) {
		h := http.Header{}
		h.Set("X-RateLimit-Remaining", "1")
		return &http.Response{StatusCode: 200, Header: h, Body: http.NoBody}, nil
	})
	request := func() *http.Request {
		return httptest.NewRequest("POST", "https://example.test", strings.NewReader(query))
	}
	if _, err := budget.send(request(), transport); err != nil || budget.available != 1 {
		t.Fatal("quota header ignored", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := budget.send(request().WithContext(ctx), transport); err != context.DeadlineExceeded {
		t.Fatalf("expected interruptible quota wait, got %v", err)
	}
}

func TestThrottledRequestReplaysBody(t *testing.T) {
	const query = `{"query":"query Catalog { books { id } }"}`
	r := httptest.NewRequest("POST", "https://example.test", strings.NewReader(query))
	calls := 0
	_, err := newBudget().send(r, mockExchange(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if string(b) != query {
			t.Error("body changed")
		}
		calls++
		return &http.Response{StatusCode: 429, Header: http.Header{}, Body: http.NoBody}, nil
	}))
	if err != nil || calls != 2 {
		t.Errorf("retry attempts %d %v", calls, err)
	}
}
