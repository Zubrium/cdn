package appconfig

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

const primaryStatementFormat = "zubrium-core-primary-v1"

var errPrimaryAuthority = errors.New("invalid or unavailable Core primary authority")

// PrimaryAuthorityConfig binds signed infrastructure leases to operator-approved
// runtime endpoints. Endpoint values name environment variables containing DSNs.
type PrimaryAuthorityConfig struct {
	Endpoint         string                       `yaml:"endpoint"`
	ServerName       string                       `yaml:"server_name"`
	CAFile           string                       `yaml:"ca_file"`
	CertificateFile  string                       `yaml:"certificate_file"`
	PrivateKeyFile   string                       `yaml:"private_key_file"`
	SigningKeyFile   string                       `yaml:"signing_key_file"`
	Timeout          string                       `yaml:"timeout"`
	MaxValidity      string                       `yaml:"max_validity"`
	MaxResponseBytes int64                        `yaml:"max_response_bytes"`
	MaxConcurrent    int                          `yaml:"max_concurrent"`
	Endpoints        map[string]map[string]string `yaml:"endpoints"`
}

type primaryStatement struct {
	Format      string                   `json:"format"`
	Challenge   []byte                   `json:"challenge"`
	Resource    platform.PrimaryResource `json:"resource"`
	EndpointID  string                   `json:"endpoint_id"`
	Generation  uint64                   `json:"generation"`
	ValidUntil  time.Time                `json:"valid_until"`
	WriteFenced bool                     `json:"write_fenced"`
}

type primarySeen struct {
	generation uint64
	endpoint   string
	until      time.Time
}
type primaryAuthority struct {
	endpoint             string
	client               *http.Client
	transport            *http.Transport
	signingKey           ed25519.PublicKey
	maxValidity, timeout time.Duration
	maxBytes             int64
	slots                chan struct{}
	endpoints            map[string]map[string]string
	mu                   sync.Mutex
	seen                 map[platform.PrimaryResource]primarySeen
}

func (c Core) resolvePrimaryAuthority(baseURL string, getenv func(string) string) (*primaryAuthority, error) {
	if c.PrimaryAuthority == nil {
		return nil, nil
	}
	if c.PrimaryMode != platform.DynamicPrimary || c.DatabaseType == platform.DatabaseTypeSQLite {
		return nil, errPrimaryAuthority
	}
	a := c.PrimaryAuthority
	u, err := url.Parse(a.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || a.ServerName == "" ||
		a.MaxResponseBytes < 1 || a.MaxResponseBytes > 1<<20 || a.MaxConcurrent < 1 || a.MaxConcurrent > 4096 {
		return nil, errPrimaryAuthority
	}
	timeout, err := time.ParseDuration(a.Timeout)
	if err != nil || timeout <= 0 {
		return nil, errPrimaryAuthority
	}
	validity, err := time.ParseDuration(a.MaxValidity)
	if err != nil || validity <= 0 {
		return nil, errPrimaryAuthority
	}
	read := func(path string) ([]byte, error) {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return nil, errPrimaryAuthority
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, errPrimaryAuthority
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		if err != nil || len(b) == 0 || len(b) > 1<<20 {
			return nil, errPrimaryAuthority
		}
		return b, nil
	}
	ca, err := read(a.CAFile)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errPrimaryAuthority
	}
	certPEM, err := read(a.CertificateFile)
	if err != nil {
		return nil, err
	}
	keyPEM, err := read(a.PrivateKeyFile)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, errPrimaryAuthority
	}
	signingPEM, err := read(a.SigningKeyFile)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(signingPEM)
	if block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 {
		return nil, errPrimaryAuthority
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errPrimaryAuthority
	}
	signingKey, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, errPrimaryAuthority
	}

	system := "system"
	if c.Sharding != nil {
		system = c.Sharding.SystemID
	}
	bases := map[string]string{system: baseURL}
	if c.Sharding != nil {
		for _, shard := range append(append([]ConfiguredShard(nil), c.Sharding.Shards...), c.Sharding.AvailableShards...) {
			bases[shard.ID] = getenv(shard.DatabaseURLEnv)
		}
	}
	if len(a.Endpoints) != len(bases) {
		return nil, errPrimaryAuthority
	}
	endpoints := make(map[string]map[string]string, len(bases))
	for resource, base := range bases {
		configured := a.Endpoints[resource]
		baseURL, err := url.Parse(base)
		if err != nil || baseURL.Host == "" || baseURL.User == nil || len(configured) == 0 || len(configured) > 256 {
			return nil, errPrimaryAuthority
		}
		endpoints[resource] = make(map[string]string, len(configured))
		for id, env := range configured {
			if !configuredShardID.MatchString(id) || !envName.MatchString(env) {
				return nil, errPrimaryAuthority
			}
			value := getenv(env)
			target, err := url.Parse(value)
			if err != nil || target.Host == "" || target.User == nil || target.Fragment != "" || target.Scheme != baseURL.Scheme ||
				target.User.String() != baseURL.User.String() || target.EscapedPath() != baseURL.EscapedPath() || target.RawQuery != baseURL.RawQuery {
				return nil, errPrimaryAuthority
			}
			endpoints[resource][id] = value
		}
	}
	tr := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: timeout}).DialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: a.ServerName, Certificates: []tls.Certificate{cert}},
		TLSHandshakeTimeout: timeout, ResponseHeaderTimeout: timeout, MaxConnsPerHost: a.MaxConcurrent,
		MaxResponseHeaderBytes: a.MaxResponseBytes, DisableKeepAlives: true}
	client := &http.Client{Transport: tr, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &primaryAuthority{endpoint: u.String(), client: client, transport: tr, signingKey: signingKey,
		maxValidity: validity, timeout: timeout, maxBytes: a.MaxResponseBytes, slots: make(chan struct{}, a.MaxConcurrent),
		endpoints: endpoints, seen: make(map[platform.PrimaryResource]primarySeen)}, nil
}

func (a *primaryAuthority) Close() {
	if a != nil && a.transport != nil {
		a.transport.CloseIdleConnections()
	}
}

// ResolvePrimary accepts only fresh, signed, challenge-bound fencing evidence.
// Credentials are selected locally and are never transmitted to the authority.
func (a *primaryAuthority) ResolvePrimary(ctx context.Context, resource platform.PrimaryResource) (platform.PrimaryLease, error) {
	fail := func() (platform.PrimaryLease, error) { return platform.PrimaryLease{}, errPrimaryAuthority }
	if a == nil || ctx == nil || resource.Kind != "database" || len(a.endpoints[resource.ID]) == 0 || resource.Identity == "" {
		return fail()
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		return fail()
	}
	var challenge [32]byte
	if _, err := rand.Read(challenge[:]); err != nil {
		return fail()
	}
	body, err := json.Marshal(struct {
		Resource  platform.PrimaryResource `json:"resource"`
		Challenge []byte                   `json:"challenge"`
	}{resource, challenge[:]})
	if err != nil {
		return fail()
	}
	callCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return fail()
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return fail()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail()
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, a.maxBytes+1))
	if err != nil || int64(len(raw)) > a.maxBytes {
		return fail()
	}
	decode := func(data []byte, target any) bool {
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
	}
	var signed struct {
		Payload   []byte `json:"payload"`
		Signature []byte `json:"signature"`
	}
	if !decode(raw, &signed) || !ed25519.Verify(a.signingKey, append([]byte(primaryStatementFormat+"\x00"), signed.Payload...), signed.Signature) {
		return fail()
	}
	var statement primaryStatement
	if !decode(signed.Payload, &statement) || statement.Format != primaryStatementFormat ||
		!bytes.Equal(statement.Challenge, challenge[:]) || statement.Resource != resource ||
		!statement.WriteFenced || statement.Generation == 0 {
		return fail()
	}
	endpoint := a.endpoints[resource.ID][statement.EndpointID]
	if endpoint == "" {
		return fail()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if callCtx.Err() != nil || !statement.ValidUntil.After(now) || statement.ValidUntil.After(now.Add(a.maxValidity)) {
		return fail()
	}
	old, exists := a.seen[resource]
	if !exists && len(a.seen) >= len(a.endpoints) {
		return fail()
	}
	if exists && (statement.Generation < old.generation || statement.Generation == old.generation &&
		(statement.EndpointID != old.endpoint || statement.ValidUntil.Before(old.until))) {
		return fail()
	}
	a.seen[resource] = primarySeen{statement.Generation, statement.EndpointID, statement.ValidUntil}
	return platform.PrimaryLease{Resource: resource, Endpoint: endpoint, Generation: statement.Generation, ValidUntil: statement.ValidUntil, WriteFenced: true}, nil
}

var _ platform.PrimaryResolver = (*primaryAuthority)(nil)
