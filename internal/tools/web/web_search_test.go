package web

import (
	"context"
	"fmt"
	"github.com/AbhaySingh002/supremo/internal/tools"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestWebSearch_RealSnapshot(t *testing.T) {
	snapshotData, err := os.ReadFile("testdata/ddg_snapshot.html")
	if err != nil {
		t.Fatalf("failed to read testdata/ddg_snapshot.html: %v", err)
	}

	client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost {
			t.Errorf("expected POST method, got %s", req.Method)
		}
		if req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("unexpected Content-Type: %s", req.Header.Get("Content-Type"))
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"text/html; charset=UTF-8"}},
			Body:       io.NopCloser(strings.NewReader(string(snapshotData))),
			Request:    req,
		}, nil
	})

	tool := &WebSearch{client: client}
	result, err := tool.Execute(context.Background(), WebSearchInput{
		Query:      "golang",
		MaxResults: 10,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Success {
		t.Fatalf("expected success, got message: %s", result.Message)
	}

	data := result.Data
	if data["status"] != string(StatusSuccess) {
		t.Fatalf("expected status %q, got %v", StatusSuccess, data["status"])
	}
	if data["count"] != float64(10) {
		t.Fatalf("expected 10 results, got %v", data["count"])
	}

	rawResults, ok := data["results"].([]any)
	if !ok || len(rawResults) != 10 {
		t.Fatalf("expected 10 parsed result items, got %d", len(rawResults))
	}

	first := rawResults[0].(map[string]any)
	if first["title"] != "The Go Programming Language" {
		t.Errorf("unexpected first title: %v", first["title"])
	}
	if first["url"] != "https://go.dev/" {
		t.Errorf("unexpected first url: %v", first["url"])
	}
	firstSnippet := first["snippet"].(string)
	if !strings.Contains(firstSnippet, "Go is an open source programming language") {
		t.Errorf("unexpected first snippet: %s", firstSnippet)
	}

	// Verify inline <b> tag handling on GitHub (index 4) and Wikipedia (index 5)
	fourth := rawResults[4].(map[string]any)
	fourthSnippet := fourth["snippet"].(string)
	if strings.Contains(fourthSnippet, "<b>") || strings.Contains(fourthSnippet, "</b>") {
		t.Errorf("snippet retained raw <b> tags: %s", fourthSnippet)
	}
	if !strings.Contains(fourthSnippet, "golang/go") {
		t.Errorf("expected golang/go in snippet: %s", fourthSnippet)
	}

	fifth := rawResults[5].(map[string]any)
	fifthSnippet := fifth["snippet"].(string)
	if strings.Contains(fifthSnippet, "<b>") || strings.Contains(fifthSnippet, "</b>") {
		t.Errorf("snippet retained raw <b> tags: %s", fifthSnippet)
	}
	if !strings.Contains(fifthSnippet, "Go (often referred to as Golang)") {
		t.Errorf("snippet corrupted word boundaries around bold tag: %s", fifthSnippet)
	}
}

func TestWebSearch_MalformedAndRedirectURLs(t *testing.T) {
	htmlBody := `
	<div class="result results_links">
		<h2 class="result__title">
			<a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fpkg.go.dev%2Ffmt&rut=1">Go fmt package</a>
		</h2>
		<a class="result__snippet">Package fmt implements formatted I/O.</a>
	</div>
	<div class="result results_links">
		<h2 class="result__title">
			<a class="result__a" href="javascript:alert('malicious')">Skipped Malicious Item</a>
		</h2>
		<a class="result__snippet">This should be skipped.</a>
	</div>
	<div class="result results_links">
		<h2 class="result__title">
			<a class="result__a" href="https://go.dev/blog">Go Blog</a>
		</h2>
		<a class="result__snippet">Official blog of the Go project.</a>
	</div>
	`

	client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"text/html"}},
			Body:       io.NopCloser(strings.NewReader(htmlBody)),
			Request:    req,
		}, nil
	})

	tool := &WebSearch{client: client}
	result, err := tool.Execute(context.Background(), WebSearchInput{Query: "go packages"})
	if err != nil || !result.Success {
		t.Fatalf("search failed: %v, %#v", err, result)
	}

	rawResults := result.Data["results"].([]any)
	if len(rawResults) != 2 {
		t.Fatalf("expected 2 valid items (1 skipped), got %d", len(rawResults))
	}

	item1 := rawResults[0].(map[string]any)
	if item1["url"] != "https://pkg.go.dev/fmt" {
		t.Errorf("expected decoded uddg url, got: %v", item1["url"])
	}

	item2 := rawResults[1].(map[string]any)
	if item2["url"] != "https://go.dev/blog" {
		t.Errorf("expected direct url, got: %v", item2["url"])
	}
}

func TestWebSearch_SnippetTruncation(t *testing.T) {
	longSnippet := strings.Repeat("A very long descriptive sentence about Go language. ", 20)
	htmlBody := fmt.Sprintf(`
	<div class="result results_links">
		<h2 class="result__title">
			<a class="result__a" href="https://example.com/long">Long Snippet Item</a>
		</h2>
		<a class="result__snippet">%s</a>
	</div>
	`, longSnippet)

	client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(htmlBody)),
			Request:    req,
		}, nil
	})

	tool := &WebSearch{client: client}
	result, err := tool.Execute(context.Background(), WebSearchInput{Query: "test"})
	if err != nil || !result.Success {
		t.Fatalf("search failed: %v", err)
	}

	rawResults := result.Data["results"].([]any)
	snippet := rawResults[0].(map[string]any)["snippet"].(string)
	if len(snippet) > maxSnippetLength+3 {
		t.Fatalf("snippet length %d exceeds max %d", len(snippet), maxSnippetLength+3)
	}
	if !strings.HasSuffix(snippet, "...") {
		t.Fatalf("expected truncated snippet to end with '...', got: %s", snippet)
	}
}

func TestWebSearch_DeepNestingAndMaliciousHTML(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 5000; i++ {
		sb.WriteString("<div><span>")
	}
	sb.WriteString(`
		<div class="result results_links">
			<h2 class="result__title">
				<a class="result__a" href="https://example.com/safe">Safe Deep Result</a>
			</h2>
			<a class="result__snippet">Nested snippet &amp; entities preserved.</a>
		</div>
	`)
	for i := 0; i < 5000; i++ {
		sb.WriteString("</span></div>")
	}

	client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(sb.String())),
			Request:    req,
		}, nil
	})

	tool := &WebSearch{client: client}
	result, err := tool.Execute(context.Background(), WebSearchInput{Query: "deep nesting"})
	if err != nil || !result.Success {
		t.Fatalf("search failed on deeply nested HTML: %v", err)
	}

	rawResults := result.Data["results"].([]any)
	if len(rawResults) != 1 {
		t.Fatalf("expected 1 result from deep nest, got %d", len(rawResults))
	}
	snippet := rawResults[0].(map[string]any)["snippet"].(string)
	if !strings.Contains(snippet, "Nested snippet & entities preserved.") {
		t.Errorf("expected unescaped entity in snippet, got: %s", snippet)
	}
}

func TestWebSearch_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
		return nil, req.Context().Err()
	})

	tool := &WebSearch{client: client}
	_, err := tool.Execute(ctx, WebSearchInput{Query: "test"})
	if err == nil {
		t.Fatalf("expected context cancellation error, got nil")
	}
}

func TestWebSearch_RateLimitedAndBlocked(t *testing.T) {
	t.Run("429 rate limited", func(t *testing.T) {
		client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Status:     "429 Too Many Requests",
				Body:       io.NopCloser(strings.NewReader("Rate limited")),
				Request:    req,
			}, nil
		})
		tool := &WebSearch{client: client}
		result, err := tool.Execute(context.Background(), WebSearchInput{Query: "test"})
		if err != nil || !result.Success {
			t.Fatalf("unexpected failure: %v", err)
		}
		if result.Data["status"] != string(StatusRateLimited) {
			t.Errorf("expected status %s, got %v", StatusRateLimited, result.Data["status"])
		}
		if result.Data["count"] != float64(0) {
			t.Errorf("expected count 0, got %v", result.Data["count"])
		}
	})

	t.Run("202 anomaly challenge", func(t *testing.T) {
		challengeHTML := `<div class="anomaly-modal">Bots use DuckDuckGo too</div>`
		client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusAccepted,
				Status:     "202 Accepted",
				Body:       io.NopCloser(strings.NewReader(challengeHTML)),
				Request:    req,
			}, nil
		})
		tool := &WebSearch{client: client}
		result, err := tool.Execute(context.Background(), WebSearchInput{Query: "test"})
		if err != nil || !result.Success {
			t.Fatalf("unexpected failure: %v", err)
		}
		if result.Data["status"] != string(StatusBlocked) {
			t.Errorf("expected status %s, got %v", StatusBlocked, result.Data["status"])
		}
	})

	t.Run("200 with anomaly modal in body", func(t *testing.T) {
		challengeHTML := `<html><body><div class="anomaly-modal__title">Unfortunately, bots use DuckDuckGo too.</div></body></html>`
		client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body:       io.NopCloser(strings.NewReader(challengeHTML)),
				Request:    req,
			}, nil
		})
		tool := &WebSearch{client: client}
		result, err := tool.Execute(context.Background(), WebSearchInput{Query: "test"})
		if err != nil || !result.Success {
			t.Fatalf("unexpected failure: %v", err)
		}
		if result.Data["status"] != string(StatusBlocked) {
			t.Errorf("expected status %s, got %v", StatusBlocked, result.Data["status"])
		}
	})

	t.Run("200 with 0 results", func(t *testing.T) {
		emptyHTML := `<html><body><p>No results found</p></body></html>`
		client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body:       io.NopCloser(strings.NewReader(emptyHTML)),
				Request:    req,
			}, nil
		})
		tool := &WebSearch{client: client}
		result, err := tool.Execute(context.Background(), WebSearchInput{Query: "nonexistent query 12345"})
		if err != nil || !result.Success {
			t.Fatalf("unexpected failure: %v", err)
		}
		if result.Data["status"] != string(StatusNoResults) {
			t.Errorf("expected status %s, got %v", StatusNoResults, result.Data["status"])
		}
	})
}

func TestWebSearch_ClampingAndValidation(t *testing.T) {
	tool := &WebSearch{}

	// Empty query
	res, err := tool.Execute(context.Background(), WebSearchInput{Query: "   "})
	if err != nil {
		t.Fatalf("expected nil err on invalid input, got: %v", err)
	}
	if res.Success {
		t.Fatalf("expected failure for empty query")
	}

	// Schema validation
	schema, ok := tool.Schema().(map[string]any)
	if !ok {
		t.Fatalf("schema is not map[string]any")
	}
	props := schema["properties"].(map[string]any)
	if props["query"] == nil || props["max_results"] == nil {
		t.Fatalf("schema missing expected properties")
	}
	if tool.Name() != "web_search" {
		t.Errorf("unexpected name: %s", tool.Name())
	}
	if tool.Capabilities() != tools.CapabilityUseNetwork {
		t.Errorf("unexpected capabilities: %v", tool.Capabilities())
	}
}

func TestWebSearch_RecoveryHints(t *testing.T) {
	// Empty query error mentions web_fetch
	tool := &WebSearch{}
	res, err := tool.Execute(context.Background(), WebSearchInput{Query: ""})
	if err != nil || res.Success {
		t.Fatalf("expected failed result for empty query: %v, %#v", err, res)
	}
	if !strings.Contains(res.Message, "web_fetch") {
		t.Errorf("expected empty query message to mention web_fetch, got: %s", res.Message)
	}

	// Direct URL search includes hint
	client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
		html := `<div class="result"><a class="result__a" href="https://example.com/target">Target</a><a class="result__snippet">Snippet</a></div>`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(html)),
			Request:    req,
		}, nil
	})
	searchTool := &WebSearch{client: client}
	result, err := searchTool.Execute(context.Background(), WebSearchInput{Query: "https://example.com/target"})
	if err != nil || !result.Success {
		t.Fatalf("search failed: %v, %#v", err, result)
	}
	msg, ok := result.Data["message"].(string)
	if !ok || !strings.Contains(msg, "web_fetch") {
		t.Errorf("expected direct URL search to include web_fetch hint in message, got: %v", result.Data["message"])
	}
}
