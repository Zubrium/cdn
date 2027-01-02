package appconfig

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestPrimaryAuthorityVerifiesFencedChallengeAndRejectsRollback(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("certificate")
	}
	var mu sync.Mutex
	mode := "valid"
	generation := uint64(2)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
			http.Error(w, "client certificate required", 403)
			return
		}
		var req struct {
			Resource  platform.PrimaryResource
			Challenge []byte
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "invalid", 400)
			return
		}
		mu.Lock()
		m, g := mode, generation
		mu.Unlock()
		statement := primaryStatement{Format: primaryStatementFormat, Challenge: req.Challenge, Resource: req.Resource,
			EndpointID: "one", Generation: g, ValidUntil: time.Now().Add(20 * time.Second), WriteFenced: true}
		switch m {
		case "challenge":
			statement.Challenge = make([]byte, 32)
		case "resource":
			statement.Resource.ID = "other"
		case "unfenced":
			statement.WriteFenced = false
		case "expired":
			statement.ValidUntil = time.Now().Add(-time.Second)
		case "long":
			statement.ValidUntil = time.Now().Add(time.Hour)
		case "unknown":
			statement.EndpointID = "unknown"
		case "changed":
			statement.EndpointID = "two"
		case "oversize":
			_, _ = w.Write(make([]byte, 65537))
			return
		}
		payload, _ := json.Marshal(statement)
		signature := ed25519.Sign(priv, append([]byte(primaryStatementFormat+"\x00"), payload...))
		if m == "signature" {
			signature[0] ^= 1
		}
		_ = json.NewEncoder(w).Encode(struct {
			Payload   []byte
			Signature []byte
		}{payload, signature})
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
	srv.StartTLS()
	defer srv.Close()
	dir := t.TempDir()
	certPath, keyPath, pubPath := filepath.Join(dir, "cert"), filepath.Join(dir, "key"), filepath.Join(dir, "signing")
	for path, data := range map[string][]byte{certPath: certPEM, keyPath: keyPEM, pubPath: pubPEM} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"ONE_URL": "postgres://user:pass@one:5432/db?sslmode=require", "TWO_URL": "postgres://user:pass@two:5432/db?sslmode=require"}
	cfg := Core{PrimaryMode: platform.DynamicPrimary, DatabaseType: platform.DatabaseTypePostgres,
		PrimaryAuthority: &PrimaryAuthorityConfig{Endpoint: srv.URL, ServerName: "localhost", CAFile: certPath, CertificateFile: certPath,
			PrivateKeyFile: keyPath, SigningKeyFile: pubPath, Timeout: "2s", MaxValidity: "1m", MaxResponseBytes: 65536, MaxConcurrent: 2,
			Endpoints: map[string]map[string]string{"system": {"one": "ONE_URL", "two": "TWO_URL"}}}}
	authority, err := cfg.resolvePrimaryAuthority("postgres://user:pass@primary:5432/db?sslmode=require", func(s string) string { return env[s] })
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	resource := platform.PrimaryResource{Kind: "database", ID: "system", Identity: "identity"}
	lease, err := authority.ResolvePrimary(context.Background(), resource)
	if err != nil || lease.Endpoint != env["ONE_URL"] || !lease.WriteFenced || lease.Generation != 2 {
		t.Fatalf("valid lease rejected: %v", err)
	}
	for _, m := range []string{"challenge", "resource", "unfenced", "expired", "long", "unknown", "changed", "signature", "oversize", "rollback"} {
		mu.Lock()
		mode = m
		generation = 2
		if m == "rollback" {
			generation = 1
		}
		mu.Unlock()
		if _, err := authority.ResolvePrimary(context.Background(), resource); err == nil {
			t.Errorf("accepted %s", m)
		}
	}
	mu.Lock()
	mode = "valid"
	generation = 3
	mu.Unlock()
	if _, err := authority.ResolvePrimary(context.Background(), resource); err != nil {
		t.Fatalf("new generation: %v", err)
	}
	if _, err := authority.ResolvePrimary(context.Background(), platform.PrimaryResource{Kind: "database", ID: "unknown", Identity: "identity"}); err == nil {
		t.Fatal("unknown resource accepted")
	}
	env["ONE_URL"] = "postgres://other:pass@one:5432/db?sslmode=require"
	if _, err := cfg.resolvePrimaryAuthority("postgres://user:pass@primary:5432/db?sslmode=require", func(s string) string { return env[s] }); err == nil {
		t.Fatal("different identity accepted")
	}
}
