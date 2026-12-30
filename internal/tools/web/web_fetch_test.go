package web

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

type webHTTPClientFunc func(*http.Request) (*http.Response, error)

func (f webHTTPClientFunc) Do(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestWebFetchExtractsReadableMarkdown(t *testing.T) {
	var request *http.Request
	client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
		request = req
		body := `<html><head><title>Readable title</title></head><body>
			<nav>Navigation should disappear</nav>
			<article>
				<h1>Readable title</h1>
				<p>This is the primary article content with enough detail to be recognized as useful prose for a reader.</p>
				<p>It contains <strong>important context</strong> and a <a href="/source">source link</a> for the language model.</p>
				<p>Another substantial paragraph keeps the focus on this article instead of nearby menus, advertisements, or footers.</p>
			</article>
			<aside>Advertisement should disappear</aside>
			<footer>Footer should disappear</footer>
			<script>ignore()</script>
		</body></html>`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})

	result, _, err := (&WebFetch{client: client}).Fetch(context.Background(), map[string]any{"url": "https://example.com/article"})
	if err != nil || !result.Success {
		t.Fatalf("web_fetch failed: %#v, %v", result, err)
	}
	if result.Data["title"] != "Readable title" {
		t.Fatalf("title = %#v", result.Data["title"])
	}
	content := result.Data["content"].(string)
	for _, want := range []string{"**important context**", "[source link](https://example.com/source)"} {
		if !strings.Contains(content, want) {
			t.Fatalf("Markdown missing %q:\n%s", want, content)
		}
	}
	for _, unwanted := range []string{"Navigation should disappear", "Advertisement should disappear", "Footer should disappear", "ignore()"} {
		if strings.Contains(content, unwanted) {
			t.Fatalf("Markdown retained clutter %q:\n%s", unwanted, content)
		}
	}
	if !strings.HasPrefix(request.UserAgent(), "Mozilla/5.0") {
		t.Fatalf("unexpected User-Agent %q", request.UserAgent())
	}
	if result.Data["status_code"] != float64(http.StatusOK) {
		t.Fatalf("status code = %#v", result.Data["status_code"])
	}
	if !strings.Contains(result.Message, "untrusted external data") {
		t.Fatalf("missing trust boundary label: %q", result.Message)
	}
}

func TestWebFetchRejectsBadResponsesAndHonorsContext(t *testing.T) {
	t.Run("status", func(t *testing.T) {
		client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Status:     "503 Service Unavailable",
				Body:       io.NopCloser(strings.NewReader("unavailable")),
				Request:    req,
			}, nil
		})
		result, _, err := (&WebFetch{client: client}).Fetch(context.Background(), map[string]any{"url": "https://example.com"})
		if err != nil || result.Success || !strings.Contains(result.Message, "503") {
			t.Fatalf("unexpected status result: %#v, %v", result, err)
		}
	})

	t.Run("download limit", func(t *testing.T) {
		client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				Status:        "200 OK",
				ContentLength: maxWebFetchBytes + 1,
				Body:          io.NopCloser(strings.NewReader("")),
				Request:       req,
			}, nil
		})
		result, _, err := (&WebFetch{client: client}).Fetch(context.Background(), map[string]any{"url": "https://example.com"})
		if err != nil || result.Success || !strings.Contains(result.Message, "5 MiB") {
			t.Fatalf("unexpected limit result: %#v, %v", result, err)
		}
	})

	t.Run("context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		client := webHTTPClientFunc(func(request *http.Request) (*http.Response, error) {
			return nil, request.Context().Err()
		})
		_, _, err := (&WebFetch{client: client}).Fetch(ctx, map[string]any{"url": "https://example.com"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context canceled", err)
		}
	})
}

func TestValidateWebFetchURLAllowsOnlyPublicHTTPDestinations(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		{"https://example.com/path", true},
		{"http://8.8.8.8", true},
		{"https://[2606:4700:4700::1111]", true},
		{"ftp://example.com", false},
		{"https://user:password@example.com", false},
		{"http://0.0.0.0", false},
		{"http://10.0.0.1", false},
		{"http://100.64.0.1", false},
		{"http://127.0.0.1", false},
		{"http://169.254.169.254", false},
		{"http://224.0.0.1", false},
		{"http://[::]", false},
		{"http://[::1]", false},
		{"http://[::ffff:127.0.0.1]", false},
		{"http://[fe80::1]", false},
		{"http://[ff02::1]", false},
		{"http://[3fff::1]", false},
		{"http://[5f00::1]", false},
		{"http://[4000::1]", false},
		{"http://[64:ff9b::14cc:f4c0]", true},
		{"http://[64:ff9b::7f00:1]", false},
		{"http://[64:ff9b::a00:1]", false},
		{"http://[64:ff9b::a9fe:a9fe]", false},
		{"http://[64:ff9b:1::14cc:f4c0]", false},
	}
	for _, test := range tests {
		t.Run(test.url, func(t *testing.T) {
			target, err := url.Parse(test.url)
			if err != nil {
				t.Fatal(err)
			}
			if got := validateWebFetchURL(target) == nil; got != test.want {
				t.Fatalf("valid = %v, want %v", got, test.want)
			}
		})
	}
}

func TestPublicDialContextValidatesAndPinsDNSResult(t *testing.T) {
	public := netip.MustParseAddr("93.184.216.34")
	private := netip.MustParseAddr("127.0.0.1")
	reservedIPv6 := netip.MustParseAddr("3fff::1")
	dialFailure := errors.New("dial stopped by test")

	nat64Public := netip.MustParseAddr("64:ff9b::14cc:f4c0")
	nat64Private := netip.MustParseAddr("64:ff9b::7f00:1")

	t.Run("pins public address", func(t *testing.T) {
		lookups := 0
		dialed := ""
		dialer := publicDialContext(
			func(context.Context, string, string) ([]netip.Addr, error) {
				lookups++
				return []netip.Addr{public}, nil
			},
			func(_ context.Context, _ string, address string) (net.Conn, error) {
				dialed = address
				return nil, dialFailure
			},
		)
		_, err := dialer(context.Background(), "tcp", "example.com:443")
		if !errors.Is(err, dialFailure) || lookups != 1 || dialed != "93.184.216.34:443" {
			t.Fatalf("error=%v lookups=%d dialed=%q", err, lookups, dialed)
		}
	})

	t.Run("pins public NAT64 address", func(t *testing.T) {
		dialed := ""
		dialer := publicDialContext(
			func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{nat64Public}, nil
			},
			func(_ context.Context, _ string, address string) (net.Conn, error) {
				dialed = address
				return nil, dialFailure
			},
		)
		_, err := dialer(context.Background(), "tcp", "html.duckduckgo.com:443")
		if !errors.Is(err, dialFailure) || dialed != "[64:ff9b::14cc:f4c0]:443" {
			t.Fatalf("error=%v dialed=%q", err, dialed)
		}
	})

	for _, ips := range [][]netip.Addr{{private}, {public, private}, {reservedIPv6}, {nat64Private}} {
		t.Run("rejects non-public DNS answer "+ips[len(ips)-1].String(), func(t *testing.T) {
			dialed := false
			dialer := publicDialContext(
				func(context.Context, string, string) ([]netip.Addr, error) { return ips, nil },
				func(context.Context, string, string) (net.Conn, error) {
					dialed = true
					return nil, dialFailure
				},
			)
			_, err := dialer(context.Background(), "tcp", "example.com:80")
			if err == nil || dialed {
				t.Fatalf("error=%v dialed=%v", err, dialed)
			}
		})
	}
}

func TestWebFetchClientChecksRedirectsWithoutEnvironmentProxy(t *testing.T) {
	client := newWebFetchClient()
	transport := client.Transport.(*http.Transport)
	if transport.Proxy != nil {
		t.Fatal("web fetch transport must not use environment proxies")
	}

	publicRequest := &http.Request{URL: mustURL(t, "https://example.com/next")}
	if err := client.CheckRedirect(publicRequest, []*http.Request{{URL: mustURL(t, "https://example.com")}}); err != nil {
		t.Fatalf("public redirect rejected: %v", err)
	}
	for _, target := range []string{"http://127.0.0.1/admin", "https://user@example.com"} {
		request := &http.Request{URL: mustURL(t, target)}
		if err := client.CheckRedirect(request, []*http.Request{{URL: mustURL(t, "https://example.com")}}); err == nil {
			t.Fatalf("unsafe redirect allowed: %s", target)
		}
	}
}

func TestWebFetchKnowsWhenABrowserWouldHelp(t *testing.T) {
	prose := "<p>" + strings.Repeat("A long enough paragraph of ordinary prose. ", 12) + "</p>"
	for name, test := range map[string]struct {
		status int
		body   string
		want   bool
	}{
		"article":           {200, "<html><body><article>" + prose + "</article><script>x()</script></body></html>", false},
		"short, no scripts": {200, "<html><body><h1>Example Domain</h1><p>For use in examples.</p></body></html>", false},
		"JavaScript shell":  {200, `<html><body><div id="root"><p>Loading, please wait.</p></div><SCRIPT src="/app.js"></SCRIPT></body></html>`, true},
		"empty":             {200, `<html><body><div id="root"></div><script src="/app.js"></script></body></html>`, true},
		"only a footer":     {200, `<html><body><div id="app"></div><footer><p>© 2026. All rights reserved</p><p>` + strings.Repeat(`<a href="https://bank.example/a/very/long/address/to/terms.page">Terms</a> `, 6) + `</p></footer><script src="/app.js"></script></body></html>`, true},
		"refuses us":        {403, "no", true},
		"does not exist":    {404, "no", false},
		"asks us to wait":   {429, "no", false},
		"server is down":    {503, "no", false},
	} {
		client := webHTTPClientFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: test.status, Status: http.StatusText(test.status), Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(test.body)), Request: req}, nil
		})
		if result, needsBrowser, err := (&WebFetch{client: client}).Fetch(context.Background(), map[string]any{"url": "https://example.com/"}); err != nil || needsBrowser != test.want {
			t.Errorf("%s: needs browser = %t, %v, %+v", name, needsBrowser, err, result)
		}
	}
}

func mustURL(t *testing.T, value string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestWebFetch_InvalidURLRecoveryHint(t *testing.T) {
	tool := &WebFetch{}
	res, _, err := tool.Fetch(context.Background(), map[string]any{"url": "golang best practices 2026"})
	if err != nil || res.Success {
		t.Fatalf("expected failed result for keywords, got %v, %#v", err, res)
	}
	if !strings.Contains(res.Message, "web_search tool instead") {
		t.Errorf("expected recovery hint pointing to web_search, got: %s", res.Message)
	}
}

func TestPublicDialContextLiveDuckDuckGo(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live network test in short mode")
	}
	client := newWebFetchClient()
	resp, err := client.Get("https://html.duckduckgo.com/")
	if err != nil {
		t.Fatalf("failed to dial html.duckduckgo.com: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 0 {
		t.Fatal("expected valid status code")
	}
}
