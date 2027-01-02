//go:build cdn_shard_recovery_acceptance

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"

	content "github.com/Zubrium/cdn/engines/content"
	"github.com/Zubrium/cdn/engines/content/domain"
	contentrepo "github.com/Zubrium/cdn/engines/content/repository"
	website "github.com/Zubrium/cdn/engines/website"
	webrepo "github.com/Zubrium/cdn/engines/website/repository"
	"github.com/Zubrium/cdn/main/internal/composition"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

// shardFaultProxy cuts only connections to the disposable secondary database.
type shardFaultProxy struct {
	listener net.Listener
	target   string
	mu       sync.Mutex
	online   bool
	pairs    map[net.Conn]net.Conn
}

func newShardFaultProxy(t *testing.T, target string) *shardFaultProxy {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &shardFaultProxy{listener: ln, target: target, online: true, pairs: make(map[net.Conn]net.Conn)}
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			go p.forward(client)
		}
	}()
	t.Cleanup(func() { _ = ln.Close(); p.setOnline(false) })
	return p
}

func (p *shardFaultProxy) forward(client net.Conn) {
	p.mu.Lock()
	if !p.online {
		p.mu.Unlock()
		_ = client.Close()
		return
	}
	upstream, err := net.DialTimeout("tcp4", p.target, 2*time.Second)
	if err != nil {
		p.mu.Unlock()
		_ = client.Close()
		return
	}
	p.pairs[client] = upstream
	p.mu.Unlock()
	done := make(chan struct{})
	go func() { _, _ = io.Copy(upstream, client); _ = upstream.Close(); _ = client.Close(); close(done) }()
	_, _ = io.Copy(client, upstream)
	_ = client.Close()
	_ = upstream.Close()
	<-done
	p.mu.Lock()
	delete(p.pairs, client)
	p.mu.Unlock()
}

func (p *shardFaultProxy) setOnline(online bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.online = online
	if !online {
		for client, upstream := range p.pairs {
			_ = client.Close()
			_ = upstream.Close()
		}
	}
}

func TestCDNShardLossAndRecovery(t *testing.T) {
	run := os.Getenv("QA_SHARD_RUN_ID")
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" ||
		!regexp.MustCompile(`^[0-9]+-[0-9]+$`).MatchString(run) {
		t.Fatal("requires an explicitly owned GitHub-hosted disposable run")
	}
	readDSN := func(name, suffix string) *url.URL {
		t.Helper()
		u, err := url.Parse(os.Getenv(name))
		if err != nil || u.Scheme != "postgres" || u.Host != "127.0.0.1:15432" ||
			u.Path != "/zubrium_qa_"+run+"_shard_"+suffix || u.User == nil {
			t.Fatalf("invalid disposable %s", name)
		}
		return u
	}
	system := readDSN("QA_SHARD_SYSTEM_DSN", "system")
	systemMigration := readDSN("QA_SHARD_SYSTEM_MIGRATION_DSN", "system")
	secondary := readDSN("QA_SHARD_SECONDARY_DSN", "secondary")
	secondaryMigration := readDSN("QA_SHARD_SECONDARY_MIGRATION_DSN", "secondary")
	proxy := newShardFaultProxy(t, secondary.Host)
	secondary.Host = proxy.listener.Addr().String()
	secondaryMigration.Host = secondary.Host
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cfg := websiteRuntimeConfig(websitePersistenceEnv{runID: run, runtimeDSN: system.String(), migrationDSN: systemMigration.String()}, websiteRunBootstrapSecret(run))
	cfg.ObjectStore = core.ObjectStoreConfig{Type: "fs", Directory: filepath.Join(t.TempDir(), "objects")}
	if err := os.MkdirAll(cfg.ObjectStore.Directory, 0700); err != nil {
		t.Fatalf("create disposable object directory: %v", err)
	}
	cfg.SessionRenewInterval = time.Minute
	cfg.Resources = core.ResourceConfig{Total: 3, PinnedConnections: 1,
		Critical:    core.ResourceLane{MaxConcurrent: 3, Reserved: 1, Queue: 32, Wait: time.Second},
		Interactive: core.ResourceLane{MaxConcurrent: 3, Reserved: 1, Queue: 64, Wait: time.Second},
		Background:  core.ResourceLane{MaxConcurrent: 2, Queue: 16, Wait: time.Second}}
	groups := core.ShardingAccess{Monitoring: "monitor", Shards: "shards", Balancing: "balance", Resources: "resources", Coordinator: "pools", Audit: "audit"}
	for _, g := range []string{"monitor", "shards", "balance", "resources", "pools", "audit"} {
		cfg.AccessGroups[g] = core.AccessLevelWrite
	}
	shardDB := cfg.Database
	shardDB.URL = secondary.String()
	hash := core.Placement{Strategy: "hash", Partitions: 2}
	single := core.Placement{Strategy: "single", Partitions: 1}
	cfg.Sharding = &core.ShardingConfig{SystemID: "system", Access: groups, MaxJournalChangeBytes: 16 << 20,
		MigrationWorker: core.MigrationWorkerConfig{Concurrency: 1, PageRows: 100, PageBytes: 32 << 20, StepsPerTask: 10, LeaseDuration: time.Minute, TaskTimeout: time.Minute, PollInterval: time.Second},
		Shards:          []core.ShardConfig{{ID: "secondary", Database: shardDB, MigrationDatabaseURL: secondaryMigration.String()}},
		Assignments:     []core.PartitionAssignment{{ModuleID: "content", Namespace: "content/workspaces", Policy: hash, Initialize: true, InitialOwners: []string{"system", "secondary"}}},
	}
	for _, ns := range website.RecordDescriptor().Namespaces {
		cfg.Sharding.Assignments = append(cfg.Sharding.Assignments, core.PartitionAssignment{ModuleID: "website", Namespace: ns.Name, Policy: single, Initialize: true, InitialOwners: []string{"system"}})
	}
	start := func() (*core.Runtime, contracts.RecordDataStore, contracts.RecordDataStore) {
		t.Helper()
		rt, _, err := core.Start(ctx, cfg)
		if err != nil {
			t.Fatalf("start disposable Core: %v", err)
		}
		t.Cleanup(func() {
			closeCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
			defer stop()
			if err := rt.CloseContext(closeCtx); err != nil {
				t.Errorf("close Core: %v", err)
			}
		})
		register := func(desc contracts.RecordDescriptor, policy core.Placement) contracts.RecordDataStore {
			t.Helper()
			if err := rt.Registry().Register(desc.OwnerID); err != nil {
				t.Fatal(err)
			}
			d := websiteCoreRecordDescriptor(desc)
			for i := range d.Namespaces {
				d.Namespaces[i].Placement = policy
			}
			store, err := rt.Data().RegisterDataModule(d)
			if err != nil {
				t.Fatalf("register %s: %v", desc.OwnerID, err)
			}
			return composition.NewCoreRecordDataStore(store)
		}
		return rt, register(content.RecordDescriptor(), hash), register(website.RecordDescriptor(), single)
	}
	rt, contentStore, siteStore := start()
	repo, err := contentrepo.New(contentStore)
	if err != nil {
		t.Fatal(err)
	}
	locales := []string{"en-US", "en-GB", "fr-FR", "de-DE", "it-IT", "es-ES", "pt-BR", "ja-JP"}
	for _, locale := range locales {
		_, err := repo.Create(ctx, domain.StoredWorkspace{Aggregate: domain.Aggregate{SnapshotID: domain.GlobalScopeID, Locale: locale, Records: []domain.Record{}}})
		if err != nil {
			t.Fatalf("create workspace %s: %v", locale, err)
		}
	}
	siteKey := webrepo.DocumentShellCurrentKey()
	value := contracts.RecordValue{Payload: []byte(`{"revision":1}`), PayloadVersion: 1, IndexData: []byte(`{"record_type":"current","revision":1}`)}
	if _, err := siteStore.Put(ctx, siteKey, value, 0); err != nil {
		t.Fatalf("seed independent Website record: %v", err)
	}

	proxy.setOnline(false)
	var healthy, unavailable string
	for _, locale := range locales {
		key := contracts.RecordKey{Namespace: "content/workspaces", ScopeType: "global", ScopeID: domain.GlobalScopeID, RecordKey: "workspace/" + locale}
		readCtx, stop := context.WithTimeout(ctx, 750*time.Millisecond)
		_, err := contentStore.Get(readCtx, key)
		stop()
		if err == nil {
			healthy = locale
		} else {
			unavailable = locale
		}
	}
	if healthy == "" || unavailable == "" {
		t.Fatalf("expected both shard outcomes, healthy=%q unavailable=%q", healthy, unavailable)
	}
	// A full Content workspace read must fail closed because its selection
	// enumeration needs both partitions, even when its own record is healthy.
	readCtx, stop := context.WithTimeout(ctx, time.Second)
	_, err = repo.Get(readCtx, healthy)
	stop()
	if err == nil {
		t.Fatal("complete Content workspace read succeeded with a missing shard")
	}
	listCtx, stop := context.WithTimeout(ctx, time.Second)
	keys, records, _, err := contentStore.List(listCtx, "content/workspaces", "global", domain.GlobalScopeID, "", nil, 100)
	stop()
	if err == nil || len(keys) != 0 || len(records) != 0 {
		t.Fatal("complete list returned a partial page")
	}
	// PostgreSQL JSONB may normalize whitespace in stored payloads.
	validSiteRecord := func(record contracts.Record) bool {
		var got struct {
			Revision int `json:"revision"`
		}
		return record.PayloadVersion == value.PayloadVersion && json.Unmarshal(record.Payload, &got) == nil && got.Revision == 1
	}
	// Independent Website reads continue concurrently while the Content shard is down.
	var readers sync.WaitGroup
	failures := make(chan error, 100)
	for i := 0; i < 4; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for j := 0; j < 25; j++ {
				readCtx, stop := context.WithTimeout(ctx, time.Second)
				record, err := siteStore.Get(readCtx, siteKey)
				stop()
				if err != nil || !validSiteRecord(record) {
					failures <- fmt.Errorf("independent Website read: %v", err)
					return
				}
			}
		}()
	}
	readers.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	if t.Failed() {
		t.FailNow()
	}

	proxy.setOnline(true)
	deadline := time.Now().Add(20 * time.Second)
	for {
		readCtx, stop := context.WithTimeout(ctx, time.Second)
		_, err = repo.Get(readCtx, unavailable)
		stop()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Content did not recover: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
	err = rt.CloseContext(closeCtx)
	closeCancel()
	if err != nil {
		t.Fatalf("close before restart: %v", err)
	}
	_, recovered, site := start()
	recoveredRepo, err := contentrepo.New(recovered)
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range locales {
		got, err := recoveredRepo.Get(ctx, locale)
		if err != nil || got.Aggregate.Locale != locale {
			t.Fatalf("restart workspace %s: %v", locale, err)
		}
	}
	restoredSite, err := site.Get(ctx, siteKey)
	if err != nil || !validSiteRecord(restoredSite) {
		t.Fatalf("restart Website: %v", err)
	}
	t.Logf("CDN shard network loss: independent Website reads=100, complete list rejected, Content workspaces recovered=%d", len(locales))
}
