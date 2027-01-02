package observability

import (
	"strings"
	"sync"
	"testing"
)

func TestSensitiveKeyNormalizationConcurrent(t *testing.T) {
	reference := strings.NewReplacer(".", "", "_", "", "-", "")
	keys := []string{"api.key", "api_key", "api-key", "service.name", "a._-b", "", "ümlaut"}
	var workers sync.WaitGroup
	for i := 0; i < 16; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for _, key := range keys {
				if got, want := sensitiveKeyNormalizer.Replace(key), reference.Replace(key); got != want {
					t.Errorf("normalize %q: got %q want %q", key, got, want)
				}
				if key != "" && strings.HasPrefix(key, "api") && !isSensitiveKey(key) {
					t.Errorf("sensitive key %q was accepted", key)
				}
			}
		}()
	}
	workers.Wait()
}

func BenchmarkSensitiveKeyNormalization(b *testing.B) {
	for _, key := range []string{"service.name", "operation.id", "resource_class"} {
		b.Run(key, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				isSensitiveKey(key)
			}
		})
	}
}
