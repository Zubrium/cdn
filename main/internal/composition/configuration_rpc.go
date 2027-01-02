package composition

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/main/internal/productconfig"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

func (c *coreComponent) startConfigurationRPC(ctx context.Context) error {
	settings := c.config.ConfigurationRPC
	if settings == nil {
		return nil
	} // Existing profiles keep their current listener during the HCL transition.
	if settings.LookupPageSize > c.config.Core.ModuleData.MaxPageSize {
		return errors.New("configuration lookup page size exceeds Core limit")
	}
	cert, err := tls.LoadX509KeyPair(settings.CertificateFile, settings.PrivateKeyFile)
	if err != nil {
		return fmt.Errorf("load configuration server certificate: %w", err)
	}
	ca, err := os.ReadFile(settings.ClientCAFile)
	if err != nil {
		return fmt.Errorf("read configuration client CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return errors.New("invalid configuration client CA")
	}
	providers := bus.AdminEngineProviders{
		Forms: func() bus.AdminFormsEngine {
			if f := c.formsHandle.Load(); f != nil {
				return f.engine
			}
			return nil
		},
		Content: func() bus.AdminContentEngine {
			if v := c.contentHandle.Load(); v != nil {
				return v.engine
			}
			return nil
		},
		Website: func() bus.AdminWebsiteEngine {
			if v := c.websiteHandle.Load(); v != nil {
				return v.service
			}
			return nil
		},
	}
	dispatcher, err := bus.NewAdminEngineBus(bus.ConcurrencyLimits{MaxInFlight: c.config.Scales.Bus.MaxInFlight}, providers)
	if err != nil {
		return fmt.Errorf("create product configuration bus: %w", err)
	}
	cfg, err := c.runtime.Configuration(core.ConfigurationOptions{SystemID: settings.SystemID, SigningKey: settings.SigningKey,
		PlanTTL: settings.PlanTTL, ReceiptTTL: settings.ReceiptTTL, MaxResources: settings.MaxResources})
	if err != nil {
		return err
	}
	bindings, err := c.registerModuleData(contracts.RecordDescriptor{
		OwnerID:    "configuration",
		Namespaces: []contracts.RecordNamespace{{Mode: contracts.RecordStoragePersistent, Name: "configuration/bindings", ScopeTypes: []string{"global"}, Fields: map[string]contracts.RecordSelectorField{}}},
	})
	if err != nil {
		return fmt.Errorf("register configuration bindings: %w", err)
	}
	registered := 0
	register := func(d core.ConfigurationDescriptor, h core.ConfigurationHandler, err error) error {
		if err != nil {
			return err
		}
		if err = cfg.Register(d, h); err == nil {
			registered++
		}
		return err
	}
	if shop := c.shopHandle.Load(); shop != nil {
		shopBus, err := bus.NewConfigurationShopBus(bus.ConcurrencyLimits{MaxInFlight: c.config.Scales.Bus.MaxInFlight}, shop, settings.ServiceCredential)
		if err != nil {
			return err
		}
		source := &productconfig.ShopSource{Bus: shopBus}
		sd, e := productconfig.ShopSourceDescriptor()
		if err := register(sd, &productconfig.Bound{Store: bindings, Driver: source, Definition: sd}, e); err != nil {
			return err
		}
		policy := &productconfig.ShopPolicy{Bus: shopBus}
		pd, e := productconfig.ShopPolicyDescriptor()
		if err := register(pd, &productconfig.Bound{Store: bindings, Driver: policy, Definition: pd}, e); err != nil {
			return err
		}
	}
	if active := c.loaderConfig.Load(); active != nil {
		store, err := c.recordDataStore(ctx, "loader")
		if err != nil {
			return err
		}
		h := &productconfig.Loader{Store: store, Bootstrap: c.config.Loader, Active: *active}
		d, e := h.Descriptor()
		if err := register(d, h, e); err != nil {
			return err
		}
	}
	if c.formsHandle.Load() != nil {
		api := &configurationFormsAPI{adapter: &adminFormsAdapter{dispatcher: dispatcher}, credential: settings.ServiceCredential}
		if _, err := api.context(ctx); err != nil {
			return fmt.Errorf("authenticate Forms configuration identity: %w", err)
		}
		h := &productconfig.Forms{API: api, PageSize: settings.LookupPageSize, MaxPages: settings.LookupMaxPages}
		d, e := h.Descriptor()
		if err := register(d, h, e); err != nil {
			return err
		}
	}
	if c.contentHandle.Load() != nil {
		api := &configurationContentAPI{adapter: &adminContentAdapter{dispatcher: dispatcher}, credential: settings.ServiceCredential}
		if _, err := api.context(ctx); err != nil {
			return fmt.Errorf("authenticate Content configuration identity: %w", err)
		}
		h := &productconfig.Locales{API: api}
		d, e := h.Descriptor()
		if err := register(d, h, e); err != nil {
			return err
		}
	}
	if content := c.contentHandle.Load(); content != nil {
		if website := c.websiteHandle.Load(); website != nil && website.projectionProvider != nil {
			contentDispatcher, err := bus.NewConfigurationContentBus(bus.ConcurrencyLimits{MaxInFlight: c.config.Scales.Bus.MaxInFlight}, content.engine, website.projectionProvider, settings.ServiceCredential)
			if err != nil {
				return fmt.Errorf("create Content configuration bus: %w", err)
			}
			h := &productconfig.Content{Bus: contentDispatcher,
				Model:   &configurationWebsiteAPI{adapter: &adminWebsiteAdapter{dispatcher: dispatcher}, credential: settings.ServiceCredential},
				Locales: &configurationContentAPI{adapter: &adminContentAdapter{dispatcher: dispatcher}, credential: settings.ServiceCredential},
			}
			d, e := productconfig.RecordsDescriptor()
			if err := register(d, h, e); err != nil {
				return err
			}
			s := &productconfig.Selections{Content: h}
			sd, e := productconfig.SelectionsDescriptor()
			if err := register(sd, &productconfig.Bound{Store: bindings, Driver: s, Definition: sd}, e); err != nil {
				return err
			}
			p := &productconfig.ContentPublication{Content: h}
			pd, e := productconfig.ContentPublicationDescriptor()
			if err := register(pd, p, e); err != nil {
				return err
			}
		}
	}
	var artifactBus contracts.Dispatcher
	if c.websiteHandle.Load() != nil {
		api := &configurationWebsiteAPI{adapter: &adminWebsiteAdapter{dispatcher: dispatcher}, credential: settings.ServiceCredential, workflow: bus.NewModuleDispatcher(c.dispatcher, "engine.website")}
		if _, err := api.context(ctx); err != nil {
			return fmt.Errorf("authenticate Website configuration identity: %w", err)
		}
		h := &productconfig.ContentModel{API: api}
		d, e := h.Descriptor()
		if err := register(d, h, e); err != nil {
			return err
		}
		validator, err := bus.NewConfigurationWebsiteBus(bus.ConcurrencyLimits{MaxInFlight: c.config.Scales.Bus.MaxInFlight}, c.websiteHandle.Load().service, settings.ServiceCredential)
		if err != nil {
			return fmt.Errorf("create Website configuration validation bus: %w", err)
		}
		snapshot := &productconfig.Snapshot{API: api, Validator: validator, PollInterval: settings.OperationPollInterval, WaitTimeout: settings.OperationWaitTimeout}
		sd, e := productconfig.SnapshotDescriptor()
		if err := register(sd, &productconfig.Bound{Store: bindings, Driver: snapshot, Definition: sd}, e); err != nil {
			return err
		}
		if c.config.FeatureImport.Enabled {
			feature := &productconfig.Feature{API: api, PollInterval: settings.OperationPollInterval, WaitTimeout: settings.OperationWaitTimeout}
			fd, e := productconfig.FeatureDescriptor()
			if err := register(fd, &productconfig.Bound{Store: bindings, Driver: feature, Definition: fd}, e); err != nil {
				return err
			}
		}
		if c.websiteHandle.Load().buildEnabled {
			files, e := contracts.NewCoreFilesClient(bus.NewModuleDispatcher(c.dispatcher, "engine.website"), func() contracts.StreamRegistrar { return bus.NewScopedStreams() })
			if e != nil {
				return e
			}
			artifactBus, e = bus.NewConfigurationArtifactBus(bus.ConcurrencyLimits{MaxInFlight: c.config.Scales.Bus.MaxInFlight}, &configurationArtifactService{website: c.websiteHandle.Load().service, files: files, credential: settings.ServiceCredential, limit: int64(c.config.Core.ModuleData.MaxPayloadBytes)})
			if e != nil {
				return e
			}
			artifact := &productconfig.Artifact{Bus: artifactBus}
			ad, e := productconfig.ArtifactDescriptor()
			if err := register(ad, &productconfig.Bound{Store: bindings, Driver: artifact, Definition: ad}, e); err != nil {
				return err
			}
			build := &productconfig.Build{Bus: validator, PollInterval: settings.OperationPollInterval, WaitTimeout: settings.OperationWaitTimeout}
			bd, e := productconfig.BuildDescriptor()
			if err := register(bd, &productconfig.Bound{Store: bindings, Driver: build, Definition: bd}, e); err != nil {
				return err
			}
		}
		page := &productconfig.Page{API: api, Validator: validator, PollInterval: settings.OperationPollInterval, WaitTimeout: settings.OperationWaitTimeout}
		pd, e := productconfig.PageDescriptor()
		if err := register(pd, &productconfig.Bound{Store: bindings, Driver: page, Definition: pd}, e); err != nil {
			return err
		}
	}
	if router := c.routerHandle.Load(); router != nil {
		dispatcher, err := bus.NewConfigurationRouterBus(bus.ConcurrencyLimits{MaxInFlight: c.config.Scales.Bus.MaxInFlight}, router.api, settings.ServiceCredential)
		if err != nil {
			return fmt.Errorf("create Router configuration bus: %w", err)
		}
		api := configurationRouterAPI{dispatcher: dispatcher}
		driver := &productconfig.Route{API: api}
		d, e := productconfig.RouteDescriptor()
		if err := register(d, &productconfig.Bound{Store: bindings, Driver: driver, Definition: d}, e); err != nil {
			return err
		}
		if router.public != nil && c.formsHandle.Load() != nil {
			form := &productconfig.FormRoute{Router: api, Forms: router.public.Forms}
			fd, e := productconfig.FormRouteDescriptor()
			if err := register(fd, &productconfig.Bound{Store: bindings, Driver: form, Definition: fd}, e); err != nil {
				return err
			}
		}
		if artifactBus != nil {
			site := &productconfig.SiteRoute{Router: api, Artifacts: artifactBus}
			sd, e := productconfig.SiteRouteDescriptor()
			if err := register(sd, &productconfig.Bound{Store: bindings, Driver: site, Definition: sd}, e); err != nil {
				return err
			}
		}
	}
	if registered == 0 {
		return errors.New("configuration RPC requires at least one configured product resource")
	}
	_, done, err := cfg.Start(ctx, core.ConfigurationListener{Address: settings.Address,
		TLS:             &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert},
		MaxRequestBytes: settings.MaxRequestBytes, MaxHeaderBytes: settings.MaxHeaderBytes, ReadHeaderTimeout: settings.ReadHeaderTimeout,
		ReadTimeout: settings.ReadTimeout, WriteTimeout: settings.WriteTimeout, IdleTimeout: settings.IdleTimeout})
	if err != nil {
		return fmt.Errorf("start configuration RPC: %w", err)
	}
	c.configurationErrors = done
	return nil
}

// These adapters authenticate the configured service identity per operation.
// The requesting operator's current group grant is independently checked by
// Core before a product handler is invoked.
type configurationFormsAPI struct {
	adapter    *adminFormsAdapter
	credential string
}

func (a *configurationFormsAPI) context(ctx context.Context) (context.Context, error) {
	return a.adapter.Authenticate(ctx, a.credential)
}
func (a *configurationFormsAPI) ListSchemas(ctx context.Context, cursor string, limit int) (contracts.AdminFormsSchemaPage, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminFormsSchemaPage{}, err
	}
	return a.adapter.ListSchemas(ctx, cursor, limit)
}
func (a *configurationFormsAPI) SaveSchema(ctx context.Context, r contracts.AdminFormsSaveSchemaRequest) (contracts.AdminFormsSchema, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminFormsSchema{}, err
	}
	return a.adapter.SaveSchema(ctx, r)
}

type configurationContentAPI struct {
	adapter    *adminContentAdapter
	credential string
}

func (a *configurationContentAPI) context(ctx context.Context) (context.Context, error) {
	return a.adapter.Authenticate(ctx, a.credential)
}
func (a *configurationContentAPI) GetLocaleConfig(ctx context.Context) (contracts.AdminContentLocaleConfig, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminContentLocaleConfig{}, err
	}
	return a.adapter.GetLocaleConfig(ctx)
}
func (a *configurationContentAPI) ReplaceLocaleConfig(ctx context.Context, r contracts.AdminContentReplaceLocaleConfigRequest) (contracts.AdminContentLocaleConfig, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminContentLocaleConfig{}, err
	}
	return a.adapter.ReplaceLocaleConfig(ctx, r)
}

type configurationWebsiteAPI struct {
	workflow   contracts.Dispatcher
	adapter    *adminWebsiteAdapter
	credential string
}

func (a *configurationWebsiteAPI) context(ctx context.Context) (context.Context, error) {
	return a.adapter.Authenticate(ctx, a.credential)
}
func (a *configurationWebsiteAPI) GetContentModel(ctx context.Context) (contracts.AdminWebsiteContentModel, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsiteContentModel{}, err
	}
	return a.adapter.GetContentModel(ctx)
}
func (a *configurationWebsiteAPI) SaveContentModel(ctx context.Context, r contracts.AdminWebsiteSaveContentModelRequest) (contracts.AdminWebsiteContentModel, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsiteContentModel{}, err
	}
	return a.adapter.SaveContentModel(ctx, r)
}

type configurationRouterAPI struct{ dispatcher contracts.Dispatcher }

func (a configurationRouterAPI) Get(ctx context.Context, id string) (contracts.Route, error) {
	return contracts.Call(ctx, a.dispatcher, contracts.ConfigurationRouteGetOperation(), contracts.ConfigurationRouteID{ID: id})
}
func (a configurationRouterAPI) Create(ctx context.Context, r contracts.ConfigurationRouteCreate) (contracts.Route, error) {
	return contracts.Call(ctx, a.dispatcher, contracts.ConfigurationRouteCreateOperation(), r)
}
func (a configurationRouterAPI) Update(ctx context.Context, r contracts.ConfigurationRouteUpdate) (contracts.Route, error) {
	return contracts.Call(ctx, a.dispatcher, contracts.ConfigurationRouteUpdateOperation(), r)
}

func (a *configurationWebsiteAPI) GetPage(ctx context.Context, id string) (contracts.AdminWebsitePage, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsitePage{}, err
	}
	return a.adapter.GetPage(ctx, id)
}
func (a *configurationWebsiteAPI) GetSnapshot(ctx context.Context, id string) (contracts.AdminWebsiteSnapshot, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsiteSnapshot{}, err
	}
	return a.adapter.GetSnapshot(ctx, id)
}
func (a *configurationWebsiteAPI) CreatePage(ctx context.Context, r contracts.AdminWebsiteCreatePageRequest) (contracts.AdminWebsitePage, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsitePage{}, err
	}
	return a.adapter.CreatePage(ctx, r)
}

func (a *configurationWebsiteAPI) CreateSnapshot(ctx context.Context, r contracts.AdminWebsiteCreateSnapshotRequest) (contracts.AdminWebsiteSnapshot, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsiteSnapshot{}, err
	}
	if a.workflow == nil {
		return contracts.AdminWebsiteSnapshot{}, contracts.ErrInvalidOperation
	}
	snapshot, err := a.adapter.CreateSnapshot(ctx, r)
	if err != nil {
		return snapshot, err
	}
	if snapshot.State == "provisioning" {
		payload, e := json.Marshal(contracts.AdminWebsiteSnapshotForkWorkflowPayload{SourceSnapshotID: snapshot.ParentID, TargetSnapshotID: snapshot.ID, TargetSnapshotRevision: snapshot.Revision})
		if e != nil {
			return snapshot, e
		}
		_, e = contracts.CallWorkflowStart(ctx, a.workflow, contracts.WorkflowStartInput{OperationID: websiteworkflow.ForkOperationID, ContractVersion: websiteworkflow.ForkContractVersion, IdempotencyKey: "configuration-snapshot-fork/" + snapshot.ID, Payload: payload})
		if e != nil {
			return snapshot, e
		}
	}
	return snapshot, nil
}

func (a *configurationWebsiteAPI) BeginFeatureImport(ctx context.Context, r contracts.AdminWebsiteImportFeatureRequest) (contracts.AdminWebsiteFeatureImport, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsiteFeatureImport{}, err
	}
	return a.adapter.BeginFeatureImport(ctx, r)
}
func (a *configurationWebsiteAPI) GetFeatureImport(ctx context.Context, id string) (contracts.AdminWebsiteFeatureImport, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsiteFeatureImport{}, err
	}
	return a.adapter.GetFeatureImport(ctx, id)
}

func (a *configurationWebsiteAPI) GetFeatureVersion(ctx context.Context, key, version string) (contracts.AdminWebsiteFeatureVersion, error) {
	ctx, err := a.context(ctx)
	if err != nil {
		return contracts.AdminWebsiteFeatureVersion{}, err
	}
	return a.adapter.GetFeatureVersion(ctx, key, version)
}
