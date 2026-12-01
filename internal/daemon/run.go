package daemon

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"time"

	"github.com/kanthorlabs/sag/internal/approval"
	"github.com/kanthorlabs/sag/internal/audit"
	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/depstore"
	"github.com/kanthorlabs/sag/internal/endpoint"
	"github.com/kanthorlabs/sag/internal/inventory"
	"github.com/kanthorlabs/sag/internal/keys"
	"github.com/kanthorlabs/sag/internal/mcpserver"
	"github.com/kanthorlabs/sag/internal/pipeline"
	"github.com/kanthorlabs/sag/internal/preflight"
	"github.com/kanthorlabs/sag/internal/secret"
)

var (
	errEnv         = errors.New("remove PG environment variables")
	errCoreLimit   = errors.New("set RLIMIT_CORE")
	errConfig      = errors.New("load config")
	errSecrets     = errors.New("load secrets")
	errMasterKey   = errors.New("master key")
	errJWTKey      = errors.New("derive JWT key")
	errApprovalKey = errors.New("derive approval key")
	errAudit       = errors.New("audit directory")
	errCertificate = errors.New("endpoint certificate")
	errResource    = errors.New("resource")
	errMCP         = errors.New("mcp server")
	errEndpoint    = errors.New("endpoint")
)

const passThroughWarning = "pass-through dialect active: test-only conformance build without C1, not a product artifact"

func stageError(stage, err error) error {
	return fmt.Errorf("%w: %w", stage, err)
}

func ApplyProcessRules() error {
	if err := removePGEnv(); err != nil {
		return stageError(errEnv, err)
	}
	if err := disableCoreDumps(); err != nil {
		return stageError(errCoreLimit, err)
	}
	return nil
}

func Run(ctx context.Context, opts Options) error {
	if err := ApplyProcessRules(); err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(opts.Log, nil))
	log.Info("sag starting", "version", opts.Version)
	if opts.WrapDialect != nil {
		log.Warn(passThroughWarning)
	}

	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return stageError(errConfig, err)
	}
	masterKeyName := cfg.Instance.MasterKeySecret()
	secretNames := cfg.SecretNames()
	if !slices.Contains(secretNames, masterKeyName) {
		secretNames = append(secretNames, masterKeyName)
	}
	creds, err := secret.Load(opts.SecretsDir, opts.SecretUID, secretNames)
	if err != nil {
		return stageError(errSecrets, err)
	}
	decodeGroupItems(ctx, log, cfg, creds)
	scrubber := newScrubber(cfg, creds)
	log = slog.New(scrubHandler(log.Handler(), scrubber))
	fatal := func(stage, err error) error {
		return stageError(stage, scrubber.Error(err))
	}
	master, err := secret.DecodeMasterKey(creds[masterKeyName])
	if err != nil {
		return fatal(errMasterKey, err)
	}
	jwtKey, err := keys.JWTKey(master, cfg.Auth.Version)
	if err != nil {
		return fatal(errJWTKey, err)
	}
	cert, err := tls.X509KeyPair(creds[string(cfg.Server.TLSCert)].Reveal(), creds[string(cfg.Server.TLSKey)].Reveal())
	if err != nil {
		return fatal(errCertificate, err)
	}

	approvalKey, err := keys.ApprovalKey(master)
	if err != nil {
		return fatal(errApprovalKey, err)
	}
	approvals := approval.NewStore(filepath.Join(opts.StateDir, approval.DirName), approvalKey)
	auditWriter, err := audit.NewFileWriter(filepath.Join(opts.StateDir, audit.DirName))
	if err != nil {
		return fatal(errAudit, err)
	}

	var loader AWSLoader
	if needsAWS(cfg) {
		if opts.testAWSLoader != nil {
			loader = opts.testAWSLoader
		} else if cfg.Storage.AWS.Profile != "" {
			provider, perr := buildStorageProvider(creds, nil, scrubber, cfg.Instance)
			if perr != nil {
				log.Error("aws sso backend failed", "error", perr.Error())
				loader = failedAWSLoader{err: perr}
			} else {
				b, berr := newAWSDaemonSSO(cfg.Storage.AWS.Region, provider)
				if berr != nil {
					log.Error("aws sso backend failed", "error", berr.Error())
					loader = failedAWSLoader{err: berr}
				} else {
					loader = b
				}
			}
		} else if b, aerr := newAWSDaemon(ctx, cfg.Storage.AWS.Region, string(cfg.Storage.AWS.Credentials)); aerr != nil {
			log.Error("aws backend failed", "error", aerr.Error())
			loader = failedAWSLoader{err: aerr}
		} else {
			loader = b
		}
	}

	inv := inventory.New()
	sched := preflight.New(preflight.Options{
		Clock:           preflight.SystemClock(),
		Inventory:       inv,
		Log:             log,
		RecheckInterval: cfg.Preflight.RecheckInterval,
	})

	sup := NewDepSupervisor(log)
	if depKey, dkErr := keys.DepTokenKey(master); dkErr == nil {
		sup.store = depstore.New(filepath.Join(opts.StateDir, "deps"), depKey)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer sup.Shutdown(cancel)

	for _, depName := range sup.startDeps(ctx, cfg, creds, log, scrubber) {
		_ = depName
	}

	reloadSrv := NewReloadServer(filepath.Join(opts.StateDir, "reload.sock"), 65532, sup, scrubber)
	go func() {
		if err := reloadSrv.Run(ctx); err != nil {
			log.Error("reload server stopped", "error", scrubber.Error(err).Error())
		}
	}()

	opened, err := openResources(ctx, log, cfg, creds, loader, scrubber, inv, approvals, opts.WrapDialect, sched, sup)
	defer func() { closeResources(log, opened) }()
	if err != nil {
		return fatal(errResource, err)
	}
	wireDepCallbacks(ctx, log, cfg, creds, approvals, inv, opened, opts.WrapDialect, sup)
	defer sched.Wait()
	sched.Start(ctx)

	mcpSrv, err := mcpserver.New(mcpserver.Options{
		Inventory: inv,
		Pipeline: pipeline.New(pipeline.Options{
			Inventory:             inv,
			MaxConcurrentPerAgent: cfg.Defaults.Limits.MaxConcurrentPerAgent,
			Scrubber:              scrubber,
			Audit:                 auditWriter,
			Log:                   log,
		}),
		Version:   opts.Version,
		DepSource: depSourceFor(cfg, sup),
	})
	if err != nil {
		return fatal(errMCP, err)
	}
	srv, err := endpoint.New(endpoint.Options{
		Listen:         cfg.Server.Listen,
		Certificate:    cert,
		AllowedOrigins: cfg.Server.AllowedOrigins,
		JWTKey:         jwtKey,
		MCP:            mcpserver.Handler(mcpSrv),
		Now:            time.Now,
		Logger:         log,
		Audit:          authAuditHook(auditWriter, log),
	})
	if err != nil {
		return fatal(errEndpoint, err)
	}
	log.Info("sag serving", "listen", cfg.Server.Listen)
	if err := srv.Run(ctx); err != nil {
		return fatal(errEndpoint, err)
	}
	return nil
}
