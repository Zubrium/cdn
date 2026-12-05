package presentation

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	appcache "github.com/Zubrium/cdn/core/application/cache"
	appcoord "github.com/Zubrium/cdn/core/application/coordination"
	appidentity "github.com/Zubrium/cdn/core/application/identity"
	appmaintenance "github.com/Zubrium/cdn/core/application/maintenance"
	"github.com/Zubrium/cdn/core/application/storage"
	"github.com/Zubrium/cdn/core/domain/access"
	"github.com/Zubrium/cdn/core/domain/engine_data"
	"github.com/Zubrium/cdn/core/infrastructure/identity"
	"github.com/Zubrium/cdn/core/infrastructure/localstorage"
	"github.com/Zubrium/cdn/core/infrastructure/objectstore"
	"github.com/Zubrium/cdn/core/infrastructure/postgres"
	coreSQLite "github.com/Zubrium/cdn/core/infrastructure/sqlite"
	"github.com/Zubrium/cdn/core/infrastructure/sqlstore"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StorageConcurrencyRuntime carries the explicit process-local read and
// authorization limits applied before any repository call reaches pgxpool.
type StorageConcurrencyRuntime struct {
	Enabled                     bool
	MaxConcurrentReads          int
	MaxConcurrentAuthorizations int
	OperationTimeout            time.Duration
}

type RuntimeConfig struct {
	Database                DatabaseConfig
	MigrationDatabaseURL    string
	ObjectStore             ObjectStoreConfig
	BootstrapSecret         string
	AtlasBinary             string
	MigrationLockTimeout    time.Duration
	AccessGroups            map[string]access.Level
	CacheMaxBytes           int64
	CacheTTL                time.Duration
	CacheShards             int
	CachePromotionInterval  int
	CoalesceEnabled         bool
	CoalesceMaxWaiters      int
	CoalesceTimeout         time.Duration
	InvalidationBatchSize   int
	InvalidationBatchWindow time.Duration
	CacheEnabled            bool
	CacheStore              appcache.StoreConfig
	CacheObserver           appcache.Observer
	Warmup                  appcache.Config
	StorageConcurrency      StorageConcurrencyRuntime
	MaxMetadataBytes        int64
	MaxObjectBytes          int64
	MaxCachedObjectBytes    int64
	MaintenanceInterval     time.Duration
	MaintenanceTimeout      time.Duration
	PendingTTL              time.Duration
	MaintenanceBatchSize    int
	SessionIdleTTL          time.Duration
	SessionAbsoluteTTL      time.Duration
	ModuleData              ModuleDataLimits
}

const MaxS3PutObjectBytes = objectstore.MaxPutObjectBytes

const (
	DatabaseTypePostgres = "postgres"
	DatabaseTypeSQLite   = "sqlite"
)

// MinRuntimeDatabaseConnections leaves one connection for LISTEN and two for
// one concurrent streaming upload's staged read and final object write.
const MinRuntimeDatabaseConnections int32 = 3

// Session stores only an authentication digest and deliberately formats as redacted.
type Session struct {
	hash      []byte
	persisted bool
}

func (Session) String() string                 { return "[redacted session]" }
func (Session) Format(state fmt.State, _ rune) { _, _ = state.Write([]byte("[redacted session]")) }

func (r *Runtime) Authenticate(ctx context.Context, secret string) (Session, error) {
	session, _, err := r.authenticatePrincipal(ctx, secret)
	return session, err
}

// CreatedSession is the one-time result of exchanging a Core credential for
// a revocable session bound to that exact credential.
type CreatedSession struct {
	Token             string
	Principal         Principal
	IdleExpiresAt     time.Time
	AbsoluteExpiresAt time.Time
}

func (r *Runtime) CreateSession(ctx context.Context, credential string) (CreatedSession, error) {
	if err := r.valid(); err != nil {
		return CreatedSession{}, err
	}
	if r.sessions == nil {
		return CreatedSession{}, ErrUnavailable
	}
	created, err := r.sessions.Create(ctx, credential)
	if err != nil {
		return CreatedSession{}, err
	}
	return CreatedSession{Token: created.Token, Principal: created.Session.Principal,
		IdleExpiresAt: created.Session.IdleExpiresAt, AbsoluteExpiresAt: created.Session.AbsoluteExpires}, nil
}

func (r *Runtime) AuthenticateSession(ctx context.Context, token string) (Session, Principal, error) {
	if err := r.valid(); err != nil {
		return Session{}, Principal{}, err
	}
	if r.sessions == nil {
		return Session{}, Principal{}, ErrUnavailable
	}
	resolved, err := r.sessions.Authenticate(ctx, token)
	if err != nil {
		return Session{}, Principal{}, err
	}
	return Session{hash: identity.HashSecret(token), persisted: true}, resolved.Principal, nil
}

func (r *Runtime) RevokeSession(ctx context.Context, token string) error {
	if err := r.valid(); err != nil {
		return err
	}
	if r.sessions == nil {
		return ErrUnavailable
	}
	return r.sessions.Revoke(ctx, token)
}

func (r *Runtime) authenticatePrincipal(ctx context.Context, secret string) (Session, access.Principal, error) {
	if err := r.valid(); err != nil {
		return Session{}, access.Principal{}, err
	}
	if r.identities == nil {
		return Session{}, access.Principal{}, ErrUnavailable
	}
	principal, err := r.identities.Authenticate(ctx, secret)
	if err != nil {
		return Session{}, access.Principal{}, err
	}
	return Session{hash: identity.HashSecret(secret)}, principal, nil
}

func (r *Runtime) actor(ctx context.Context, session Session) (access.Principal, error) {
	if err := r.valid(); err != nil {
		return access.Principal{}, err
	}
	if r.identities == nil {
		return access.Principal{}, ErrUnavailable
	}
	if session.persisted {
		if r.sessions == nil {
			return access.Principal{}, ErrUnavailable
		}
		resolved, err := r.sessions.ResolveHash(ctx, session.hash)
		if err != nil {
			return access.Principal{}, err
		}
		return resolved.Principal, nil
	}
	return r.identities.AuthenticateHash(ctx, session.hash)
}

type DatabaseConfig struct {
	Type                                                     string
	URL                                                      string
	SQLitePath                                               string
	SQLiteBusyTimeout                                        time.Duration
	MinConnections, MaxConnections                           int32
	ConnectTimeout, MaxLifetime, MaxIdleTime, HealthInterval time.Duration
}

type ObjectStoreConfig struct {
	Type      string
	Directory string
	S3        S3Config
}

type S3Config struct {
	Endpoint, Region, Bucket, AccessKey, SecretKey string
	PathStyle                                      bool
	AllowInsecureHTTP                              bool
	InsecureAllowedHosts                           []string
}

type Runtime struct {
	database                   sqlstore.Pool
	pgDatabase                 *pgxpool.Pool
	sqliteDatabase             *coreSQLite.Database
	objects                    objectstore.Store
	localLocks                 []*localstorage.Lock
	files                      storage.Service
	fileIndex                  storage.IndexService
	staging                    storage.StagingService
	engineDataRepository       engine_data.Repository
	identities                 *appidentity.Service
	sessions                   *appidentity.SessionService
	maintenance                *appmaintenance.Service
	byteCache                  storage.ByteCache
	cacheStore                 *appcache.Store
	warmup                     *appcache.Runner
	refreshDone                chan struct{}
	Registry                   *Registry
	cancel                     context.CancelFunc
	done                       chan struct{}
	notifyDone                 chan struct{}
	errors                     chan error
	closeMu                    sync.Mutex
	closed                     bool
	moduleDataMu               sync.Mutex
	moduleData                 map[string]struct{}
	moduleDataLimits           ModuleDataLimits
	coordinatorMu              sync.RWMutex
	coordinator                *appcoord.Service
	coordinatorStarting        bool
	coordinatorShutdownTimeout time.Duration
}

// Start verifies the private storage boundary, initializes a fresh Atlas schema
// if necessary, and creates the bootstrap account only after migration succeeds.
func Start(ctx context.Context, cfg RuntimeConfig) (*Runtime, string, error) {
	if err := validateRuntimeConfig(cfg); err != nil {
		return nil, "", err
	}
	var localLocks []*localstorage.Lock
	if cfg.ObjectStore.Type == string(objectstore.TypeFS) {
		lock, err := localstorage.Acquire(filepath.Join(cfg.ObjectStore.Directory, ".website-engine.lock"))
		if err != nil {
			return nil, "", err
		}
		localLocks = append(localLocks, lock)
	}
	started := false
	defer func() {
		if !started {
			for i := len(localLocks) - 1; i >= 0; i-- {
				_ = localLocks[i].Close()
			}
		}
	}()
	objects, err := objectstore.Open(ctx, objectstore.Config{
		Type: objectstore.Type(cfg.ObjectStore.Type), Directory: cfg.ObjectStore.Directory,
		S3: objectstore.S3Config(cfg.ObjectStore.S3),
	})
	if err != nil {
		return nil, "", err
	}
	objectStoreStarted := false
	defer func() {
		if !objectStoreStarted {
			_ = objects.Close()
		}
	}()
	if recovery, ok := objects.(interface{ Recover(context.Context) error }); ok {
		if err := recovery.Recover(ctx); err != nil {
			return nil, "", fmt.Errorf("recover local object store: %w", err)
		}
	}
	database, pool, sqliteDatabase, err := openRuntimeDatabase(ctx, cfg)
	if err != nil {
		return nil, "", err
	}
	failed := true
	defer func() {
		if failed {
			_ = database.Close()
		}
	}()
	identities, err := appidentity.NewService(postgres.IdentityRepository{Pool: database})
	if err != nil {
		return nil, "", fmt.Errorf("initialize Core identity service: %w", err)
	}
	sessions, err := appidentity.NewSessionService(postgres.IdentityRepository{Pool: database}, cfg.SessionIdleTTL, cfg.SessionAbsoluteTTL)
	if err != nil {
		return nil, "", fmt.Errorf("initialize Core sessions service: %w", err)
	}
	secret, _, err := identities.Bootstrap(ctx, cfg.BootstrapSecret, cfg.AccessGroups)
	if err != nil {
		return nil, "", fmt.Errorf("bootstrap Core: %w", err)
	}
	metadata := postgres.Objects{Pool: database}
	writer := postgres.Creator{Pool: database, Store: objects, MaxMetadataBytes: cfg.MaxMetadataBytes}

	byteCache := legacyByteCache(cfg)
	files := storage.NewService(metadata, objects, writer, writer, writer, byteCache,
		cfg.MaxObjectBytes, cfg.MaxMetadataBytes, cfg.MaxCachedObjectBytes, cfg.CacheTTL)

	var cacheStore *appcache.Store
	var warmup *appcache.Runner
	if cfg.CacheEnabled {
		epoch := postgres.CacheEpochSource{Pool: database}
		storeConfig := newCacheStoreConfig(cfg, epoch)
		cacheStore, err = appcache.NewStore(storeConfig)
		if err != nil {
			return nil, "", fmt.Errorf("initialize Core cache: %w", err)
		}
		authorizer := coreAuthorizer{metadata: metadata, epoch: epoch}
		files = files.WithAuthorizationCache(cacheStore, authorizer)
		warmup, err = appcache.NewRunner(cfg.Warmup, appcache.Dependencies{
			Store: cacheStore, Observer: cfg.CacheObserver, Authorizer: authorizer,
			Metadata: coreMetadataSource{metadata: metadata}, Bytes: coreBytesSource{bytes: objects}, Epoch: epoch,
		})
		if err != nil {
			return nil, "", fmt.Errorf("initialize Core cache warm-up: %w", err)
		}
		result, runErr := warmup.Run(ctx)
		if runErr != nil || !result.Ready {
			if runErr == nil {
				runErr = errors.New("required cache warm-up keys were not ready")
			}
			return nil, "", fmt.Errorf("warm Core caches: %w", runErr)
		}
	}
	if cfg.StorageConcurrency.Enabled {
		files = files.WithConcurrency(
			cfg.StorageConcurrency.MaxConcurrentReads,
			cfg.StorageConcurrency.MaxConcurrentAuthorizations,
			cfg.StorageConcurrency.OperationTimeout, cfg.CacheObserver)
	}

	fileIndex := storage.NewIndexService(postgres.FileIndexRepository{Pool: database})
	staging := storage.NewStagingService(postgres.StagingRepository{Pool: database, Store: objects, MaxBytes: cfg.MaxObjectBytes}, cfg.MaxObjectBytes)
	engineDataRepository := postgres.EngineDataRepository{Pool: database}
	maintenanceService, err := appmaintenance.NewService(
		postgres.MaintenanceRepository{Pool: database, Store: objects}, cfg.PendingTTL, cfg.MaintenanceBatchSize)
	if err != nil {
		return nil, "", fmt.Errorf("initialize Core maintenance service: %w", err)
	}
	workerCtx, cancel := context.WithCancel(context.Background())
	r := &Runtime{
		database: database, pgDatabase: pool, sqliteDatabase: sqliteDatabase, objects: objects, files: files, fileIndex: fileIndex, staging: staging,
		engineDataRepository: engineDataRepository,
		identities:           identities, sessions: sessions, maintenance: maintenanceService,
		byteCache: byteCache, cacheStore: cacheStore, warmup: warmup,
		localLocks:       localLocks,
		moduleDataLimits: cfg.ModuleData,
		Registry:         NewRegistry(), cancel: cancel, done: make(chan struct{}), notifyDone: make(chan struct{}), errors: make(chan error, 8),
	}
	if warmup != nil {
		r.refreshDone = make(chan struct{})
		go func() {
			defer close(r.refreshDone)
			if err := warmup.RefreshLoop(workerCtx); err != nil {
				r.report(err)
			}
		}()
	}
	go r.maintain(workerCtx, cfg)
	go r.listenInvalidations(workerCtx, cfg.InvalidationBatchSize, cfg.InvalidationBatchWindow)
	failed = false
	objectStoreStarted = true
	started = true
	return r, secret, nil
}

func openRuntimeDatabase(ctx context.Context, cfg RuntimeConfig) (sqlstore.Pool, *pgxpool.Pool, *coreSQLite.Database, error) {
	switch cfg.Database.Type {
	case DatabaseTypePostgres:
		migrationDatabase := cfg.Database
		migrationDatabase.URL = cfg.MigrationDatabaseURL
		migrationDatabase.MinConnections = 0
		migrationDatabase.MaxConnections = 2
		migrationPool, err := postgres.Open(ctx, postgresPoolConfig(migrationDatabase))
		if err != nil {
			return nil, nil, nil, fmt.Errorf("open Core migration database: %w", err)
		}
		if err := postgres.Migrate(ctx, migrationPool, cfg.AtlasBinary, cfg.MigrationLockTimeout); err != nil {
			migrationPool.Close()
			return nil, nil, nil, fmt.Errorf("migrate Core schema with Atlas: %w", err)
		}
		migrationPool.Close()
		pool, err := postgres.Open(ctx, postgresPoolConfig(cfg.Database))
		if err != nil {
			return nil, nil, nil, err
		}
		if err := postgres.ValidateRuntimeAccess(ctx, pool); err != nil {
			pool.Close()
			return nil, nil, nil, err
		}
		return sqlstore.WrapPostgreSQL(pool), pool, nil, nil
	case DatabaseTypeSQLite:
		database, err := coreSQLite.Open(ctx, coreSQLite.Config{
			Path: cfg.Database.SQLitePath, MaxConnections: int(cfg.Database.MaxConnections), BusyTimeout: cfg.Database.SQLiteBusyTimeout,
		})
		if err != nil {
			return nil, nil, nil, fmt.Errorf("open Core SQLite database: %w", err)
		}
		return database.RelationalPool(), nil, database, nil
	default:
		return nil, nil, nil, errors.New("core database type must be postgres or sqlite")
	}
}

func postgresPoolConfig(cfg DatabaseConfig) postgres.PoolConfig {
	return postgres.PoolConfig{
		URL: cfg.URL, MinConnections: cfg.MinConnections, MaxConnections: cfg.MaxConnections,
		ConnectTimeout: cfg.ConnectTimeout, MaxLifetime: cfg.MaxLifetime,
		MaxIdleTime: cfg.MaxIdleTime, HealthInterval: cfg.HealthInterval,
	}
}

func validateRuntimeConfig(cfg RuntimeConfig) error {
	if cfg.CacheMaxBytes <= 0 || int64(int(cfg.CacheMaxBytes)) != cfg.CacheMaxBytes || cfg.CacheTTL <= 0 ||
		cfg.MaxMetadataBytes <= 0 || cfg.MaxMetadataBytes > 16<<20 || cfg.MaxObjectBytes <= 0 || cfg.MaxCachedObjectBytes < 0 || cfg.MaxCachedObjectBytes > cfg.MaxObjectBytes || cfg.MaxCachedObjectBytes > cfg.CacheMaxBytes ||
		cfg.MaxObjectBytes > MaxS3PutObjectBytes || cfg.MaintenanceInterval <= 0 || cfg.MaintenanceTimeout <= 0 || cfg.PendingTTL <= 0 || cfg.MaintenanceBatchSize <= 0 ||
		cfg.SessionIdleTTL <= 0 || cfg.SessionAbsoluteTTL < cfg.SessionIdleTTL || cfg.SessionAbsoluteTTL > 365*24*time.Hour || !ValidModuleDataLimits(cfg.ModuleData) {
		return errors.New("invalid core storage, Atlas, or maintenance configuration")
	}
	switch cfg.Database.Type {
	case DatabaseTypePostgres:
		if cfg.MigrationDatabaseURL == "" || cfg.AtlasBinary == "" || cfg.MigrationLockTimeout <= 0 || cfg.Database.MaxConnections < MinRuntimeDatabaseConnections {
			return errors.New("PostgreSQL requires separate runtime/migration credentials, Atlas, and explicit pool limits")
		}
		if err := ValidateDatabaseURLs(cfg.Database.URL, cfg.MigrationDatabaseURL); err != nil {
			return err
		}
	case DatabaseTypeSQLite:
		if cfg.Database.URL != "" || cfg.MigrationDatabaseURL != "" || cfg.AtlasBinary != "" || cfg.MigrationLockTimeout != 0 ||
			cfg.Database.SQLitePath == "" || !filepath.IsAbs(cfg.Database.SQLitePath) || filepath.Clean(cfg.Database.SQLitePath) != cfg.Database.SQLitePath || cfg.Database.SQLitePath == string(filepath.Separator) ||
			cfg.Database.MinConnections != 0 || cfg.Database.MaxConnections < 1 || cfg.Database.SQLiteBusyTimeout < time.Millisecond ||
			cfg.Database.ConnectTimeout != 0 || cfg.Database.MaxLifetime != 0 || cfg.Database.MaxIdleTime != 0 || cfg.Database.HealthInterval != 0 {
			return errors.New("SQLite requires a private absolute path and explicit connection/busy-timeout limits without PostgreSQL settings")
		}
	default:
		return errors.New("core database type must be postgres or sqlite")
	}
	if cfg.AccessGroups == nil {
		return errors.New("core access_groups must be configured explicitly")
	}
	for key, level := range cfg.AccessGroups {
		if !ValidAccessGroupKey(key) || level > access.LevelWrite {
			return errors.New("invalid configured access group")
		}
	}
	if cfg.CacheEnabled {
		if cfg.CacheObserver == nil {
			return errors.New("core cache observer is not configured")
		}
		// Epoch source and cache factory are internal Core dependencies and
		// are injected by newCacheStoreConfig; only operator bounds are
		// validated before the runtime starts.
		if err := cfg.CacheStore.ValidateBounds(); err != nil {
			return fmt.Errorf("invalid core cache configuration: %w", err)
		}
		if err := cfg.Warmup.Validate(); err != nil {
			return fmt.Errorf("invalid core cache warm-up configuration: %w", err)
		}
	}
	if cfg.StorageConcurrency.Enabled {
		limits := cfg.StorageConcurrency
		if limits.MaxConcurrentReads <= 0 || limits.MaxConcurrentAuthorizations <= 0 || limits.OperationTimeout <= 0 {
			return errors.New("invalid core storage concurrency configuration")
		}
		if int64(limits.MaxConcurrentReads) > int64(cfg.Database.MaxConnections) || int64(limits.MaxConcurrentAuthorizations) > int64(cfg.Database.MaxConnections) {
			return errors.New("core storage concurrency exceeds the database connection budget")
		}
	}
	return nil
}

// ValidateDatabaseURLs keeps runtime DML and Atlas schema privileges on
// separate PostgreSQL identities while ensuring both credentials target the
// same database name.
func ValidateDatabaseURLs(runtimeURL, migrationURL string) error {
	runtimeDB, runtimeErr := pgxpool.ParseConfig(runtimeURL)
	migrationDB, migrationErr := pgxpool.ParseConfig(migrationURL)
	if runtimeErr != nil || migrationErr != nil || runtimeDB.ConnConfig.Database == "" ||
		runtimeDB.ConnConfig.Database != migrationDB.ConnConfig.Database ||
		runtimeDB.ConnConfig.Host != migrationDB.ConnConfig.Host || runtimeDB.ConnConfig.Port != migrationDB.ConnConfig.Port ||
		runtimeDB.ConnConfig.User == migrationDB.ConnConfig.User {
		return errors.New("core runtime and Atlas migration URLs must target the same PostgreSQL server and database with separate users")
	}
	return nil
}

func (r *Runtime) Close() error {
	if r == nil {
		return errors.New("invalid core runtime")
	}
	timeout := r.coordinatorShutdownDuration()
	if timeout <= 0 {
		return r.CloseContext(context.Background())
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return r.CloseContext(ctx)
}

// CloseContext stops the Coordinator and all Core background processes before
// closing the selected Core database. A timed out shutdown leaves the pool open so cooperative
// task handlers can finish safely and a later call can await cleanup.
func (r *Runtime) CloseContext(ctx context.Context) error {
	if r == nil || r.database == nil || ctx == nil {
		return errors.New("invalid core runtime")
	}
	r.closeMu.Lock()
	defer r.closeMu.Unlock()
	if r.closed {
		return nil
	}
	if err := r.closeCoordinator(ctx); err != nil {
		return err
	}
	if r.cancel != nil {
		r.cancel()
		for _, done := range []<-chan struct{}{r.done, r.notifyDone, r.refreshDone} {
			if done == nil {
				continue
			}
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	if r.objects != nil {
		if err := r.objects.Close(); err != nil {
			return fmt.Errorf("close Core object store: %w", err)
		}
		r.objects = nil
	}
	if err := r.database.Close(); err != nil {
		return fmt.Errorf("close Core database: %w", err)
	}
	r.database = nil
	r.pgDatabase = nil
	r.sqliteDatabase = nil
	for i := len(r.localLocks) - 1; i >= 0; i-- {
		if err := r.localLocks[i].Close(); err != nil {
			return fmt.Errorf("release Core local storage lock: %w", err)
		}
	}
	r.localLocks = nil
	r.closed = true
	return nil
}

func (r *Runtime) coordinatorShutdownDuration() time.Duration {
	if r == nil {
		return 0
	}
	r.coordinatorMu.RLock()
	defer r.coordinatorMu.RUnlock()
	return r.coordinatorShutdownTimeout
}

func (r *Runtime) valid() error {
	if r == nil || r.database == nil {
		return errors.New("invalid core runtime")
	}
	return nil
}

// RecoverBootstrap is an operator-only recovery utility. It assumes the fresh
// database schema is already installed and never runs DDL itself.
func RecoverBootstrap(ctx context.Context, cfg DatabaseConfig) (string, error) {
	var database sqlstore.Pool
	var closeDatabase func() error
	switch cfg.Type {
	case DatabaseTypePostgres:
		pool, err := postgres.Open(ctx, postgresPoolConfig(cfg))
		if err != nil {
			return "", err
		}
		database, closeDatabase = sqlstore.WrapPostgreSQL(pool), func() error { pool.Close(); return nil }
	case DatabaseTypeSQLite:
		db, err := coreSQLite.OpenExisting(ctx, coreSQLite.Config{
			Path: cfg.SQLitePath, MaxConnections: int(cfg.MaxConnections), BusyTimeout: cfg.SQLiteBusyTimeout,
		})
		if err != nil {
			return "", err
		}
		database, closeDatabase = db.RelationalPool(), db.Close
	default:
		return "", errors.New("core database type must be postgres or sqlite")
	}
	defer closeDatabase()
	identities, err := appidentity.NewService(postgres.IdentityRepository{Pool: database})
	if err != nil {
		return "", err
	}
	return identities.RecoverBootstrapCredential(ctx)
}
