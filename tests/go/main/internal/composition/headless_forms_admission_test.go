//go:build full && configuration_acceptance && !devfixtures && !router

package composition

import (
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// A low upload limit must not reject independent form sessions on the
// dedicated public bus. The enclosing fixture sets upload concurrency to one.
func checkHeadlessConcurrentForms(t *testing.T, ctx context.Context, base string) {
	t.Helper()
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 16}}
	defer client.CloseIdleConnections()
	const requests = 16
	start := make(chan struct{})
	failures := make(chan string, requests)
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/forms/contact/session", nil)
			if err != nil {
				failures <- "request"
				return
			}
			req.Header.Set("Origin", "http://127.0.0.1:8080")
			resp, err := client.Do(req)
			if err != nil {
				failures <- "transport"
				return
			}
			_, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if resp.StatusCode != http.StatusCreated || readErr != nil {
				failures <- http.StatusText(resp.StatusCode)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Errorf("concurrent form session: %s", failure)
	}
	if !t.Failed() {
		t.Log("HEADLESS_FORMS_ADMISSION result=PASS sessions=16/16 upload_limit=1")
	}
}
