package endpoint

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestHTTPAndJSEndpointsRoundTrip(t *testing.T) {
	var mu sync.Mutex
	store := map[string][]byte{}
	seq := 0

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/multipart-messy":
			f, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			defer f.Close()
			data, _ := io.ReadAll(f)
			mu.Lock()
			seq++
			id := fmt.Sprintf("f%d.gif", seq)
			store[id] = data
			mu.Unlock()
			// Messy JSON with escaped slashes and no standard schema
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `{"ok":1,"nested":{"link":"%s/raw/%s?token=abc"}}`, srv.URL, id)

		case r.Method == http.MethodPut && r.URL.Path == "/raw-put":
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			seq++
			id := fmt.Sprintf("r%d.bin", seq)
			store[id] = data
			mu.Unlock()
			fmt.Fprintf(w, "%s/raw/%s", srv.URL, id)

		case r.Method == http.MethodGet && len(r.URL.Path) > 5 && r.URL.Path[:5] == "/raw/":
			id := r.URL.Path[5:]
			mu.Lock()
			data, ok := store[id]
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Declarative HTTP multipart with fallback auto-URL-scan + StripQuery + AES-256 + GIF disguise
	epHTTP := &EndpointConfig{
		ID:             "test-http",
		Name:           "Messy Image Host",
		Type:           "http",
		Enabled:        true,
		Encrypt:        true,
		Disguise:       "gif",
		UploadURL:      srv.URL + "/multipart-messy",
		Method:         "POST",
		BodyMode:       "multipart",
		FileField:      "file",
		AutoExtractURL: true,
		StripQuery:     true,
	}
	res1 := TestEndpoint(context.Background(), epHTTP)
	if !res1.OK || !res1.SHA256Match {
		t.Fatalf("HTTP multipart roundtrip failed: %+v", res1)
	}

	// 2. Declarative HTTP raw PUT with PNG disguise
	epRaw := &EndpointConfig{
		ID:             "test-raw",
		Name:           "Raw PUT",
		Type:           "http",
		Enabled:        true,
		Encrypt:        true,
		Disguise:       "png",
		UploadURL:      srv.URL + "/raw-put",
		Method:         "PUT",
		BodyMode:       "raw",
		AutoExtractURL: true,
	}
	res2 := TestEndpoint(context.Background(), epRaw)
	if !res2.OK || !res2.SHA256Match {
		t.Fatalf("HTTP raw PUT roundtrip failed: %+v", res2)
	}

	// 3. JavaScript custom endpoint (mixfile-scripts compatible)
	epJS := &EndpointConfig{
		ID:       "test-js",
		Name:     "JS Script",
		Type:     "js",
		Enabled:  true,
		Encrypt:  true,
		Disguise: "webp",
		Script: fmt.Sprintf(`
			setReferer("%s/");
			const formData = { file: [IMAGE_DATA, "1.webp", "image/webp"] };
			const res = request("POST", "%s/multipart-messy", formData, { "X-Test": "1" });
			print("status=" + res.statusCode);
			const obj = JSON.parse(res.text);
			obj.nested.link;
		`, srv.URL, srv.URL),
	}
	res3 := TestEndpoint(context.Background(), epJS)
	if !res3.OK || !res3.SHA256Match || len(res3.Logs) == 0 {
		t.Fatalf("JS endpoint roundtrip failed: %+v", res3)
	}

	// 4. JS infinite loop timeout sandbox
	epHang := &EndpointConfig{
		ID:         "test-hang",
		Name:       "Hang",
		Type:       "js",
		Enabled:    true,
		TimeoutSec: 1,
		Retries:    1,
		Script:     "while(true){}",
	}
	res4 := TestEndpoint(context.Background(), epHang)
	if res4.OK {
		t.Fatalf("expected timeout failure for infinite loop JS")
	}
}
