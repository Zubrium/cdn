package composition

import (
	"context"
	"net/http"
	"testing"
	"time"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
)

func TestPrivateHealthListenerHasNoProductOrAdminAPI(t *testing.T) {
	health := &healthComponent{config: appconfig.HTTPServerConfig{
		ListenAddress: "127.0.0.1:0", ReadHeaderTimeout: time.Second,
		ReadTimeout: time.Second, WriteTimeout: time.Second, IdleTimeout: time.Second, MaxHeaderBytes: 8192,
	}}
	if err := health.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer health.Stop(context.Background())
	client := &http.Client{Timeout: time.Second}
	for path, status := range map[string]int{"/healthz": 204, "/readyz": 503, "/admin/": 404, "/api/admin": 404, "/rpc": 404} {
		resp, err := client.Get("http://" + health.Address() + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("%s status=%d want=%d", path, resp.StatusCode, status)
		}
	}
}
