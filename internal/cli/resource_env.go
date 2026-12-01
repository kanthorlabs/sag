package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kanthorlabs/sag/internal/approval"
	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/daemon"
	"github.com/kanthorlabs/sag/internal/depstore"
	"github.com/kanthorlabs/sag/internal/keys"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssm"
)

type resourceTarget struct {
	Adapter   core.Adapter
	Config    core.ResourceConfig
	Cred      secret.Credential
	Approvals *approval.Store
	Closer    func()
}

var (
	loadResource  = resourceFromPaths
	loadApprovals = approvalsFromPaths
	newAWSBackend = func(ctx context.Context, region, creds string) (daemon.AWSLoader, error) {
		return awssm.NewDaemon(ctx, region, creds)
	}
)

func approvalsFromPaths() (*approval.Store, error) {
	cfg, err := config.Load(paths.Config)
	if err != nil {
		return nil, err
	}
	masterKeyName := cfg.Instance.MasterKeySecret()
	creds, err := secret.Load(paths.Secrets, paths.SecretUID, []string{masterKeyName})
	if err != nil {
		return nil, err
	}
	master, err := secret.DecodeMasterKey(creds[masterKeyName])
	if err != nil {
		return nil, err
	}
	key, err := keys.ApprovalKey(master)
	if err != nil {
		return nil, err
	}
	return approval.NewStore(filepath.Join(paths.State, approval.DirName), key), nil
}

func resourceFromPaths(name string) (resourceTarget, error) {
	cfg, err := config.Load(paths.Config)
	if err != nil {
		return resourceTarget{}, err
	}
	r, ok := cfg.Resources[name]
	if !ok {
		return resourceTarget{}, fmt.Errorf("resource %q is not in the config", name)
	}
	adapter, ok := core.Lookup(r.Kind)
	if !ok {
		return resourceTarget{}, fmt.Errorf("resource %q has unknown kind %q", name, r.Kind)
	}

	masterKeyName := cfg.Instance.MasterKeySecret()
	secretNames := []string{masterKeyName}
	for _, ref := range []config.SecretRef{r.Connection, r.TLSCA} {
		if ref == "" || slices.Contains(daemon.AWSRefs(r), ref) {
			continue
		}
		s := string(ref)
		if item, _, isGroup := strings.Cut(s, "#"); isGroup {
			secretNames = append(secretNames, item)
		} else {
			secretNames = append(secretNames, s)
		}
	}
	for _, depName := range r.Via {
		if d, ok := cfg.Dependencies[depName]; ok && d.Kind == "aws-ssm" {
			secretNames = append(secretNames, daemon.DependencySecretName(cfg.Instance, depName))
		}
	}
	creds, err := secret.Load(paths.Secrets, paths.SecretUID, secretNames)
	if err != nil {
		return resourceTarget{}, err
	}
	for _, ref := range []config.SecretRef{r.Connection, r.TLSCA} {
		if ref == "" || slices.Contains(daemon.AWSRefs(r), ref) {
			continue
		}
		s := string(ref)
		item, key, isGroup := strings.Cut(s, "#")
		if !isGroup {
			continue
		}
		blob := creds[item].Reveal()
		cred, groupErr := daemon.ExtractGroupKey(blob, item, key)
		if groupErr != nil {
			return resourceTarget{}, fmt.Errorf("resource %q: %w", name, groupErr)
		}
		delete(creds, item)
		creds[s] = cred
	}
	if len(daemon.AWSRefs(r)) > 0 {
		ctx := context.Background()
		backend, err := newAWSBackend(ctx, cfg.Storage.AWS.Region, string(cfg.Storage.AWS.Credentials))
		if err != nil {
			return resourceTarget{}, fmt.Errorf("resource %q: aws-sm backend: %w", name, err)
		}
		creds, err = daemon.LoadAWSRefs(ctx, backend, r, creds)
		if err != nil {
			return resourceTarget{}, fmt.Errorf("resource %q: load from aws-sm: %w", name, err)
		}
	}

	master, err := secret.DecodeMasterKey(creds[masterKeyName])
	if err != nil {
		return resourceTarget{}, err
	}
	key, err := keys.ApprovalKey(master)
	if err != nil {
		return resourceTarget{}, err
	}
	store := approval.NewStore(filepath.Join(paths.State, approval.DirName), key)

	var (
		sup    *daemon.DepSupervisor
		closer func()
	)
	if len(r.Via) > 0 {
		depName := r.Via[0]
		d, ok := cfg.Dependencies[depName]
		if !ok {
			return resourceTarget{}, fmt.Errorf("dependency %s: not found", depName)
		}
		factory, ok := core.LookupDep(d.Kind)
		if !ok {
			return resourceTarget{}, fmt.Errorf("dependency %s: unknown kind %s", depName, d.Kind)
		}
		log := slog.New(slog.NewJSONHandler(io.Discard, nil))
		var depStore *depstore.Store
		if depKey, dkErr := keys.DepTokenKey(master); dkErr == nil {
			depStore = depstore.New(filepath.Join(paths.State, "deps"), depKey)
		}
		dcfg, err := daemon.DependencyOpenConfig(depName, d, creds, depStore, scrub.New(nil), log, cfg.Instance)
		if err != nil {
			return resourceTarget{}, fmt.Errorf("dependency %s: %w", depName, err)
		}
		dep, err := factory.Open(dcfg, nil)
		if err != nil {
			return resourceTarget{}, fmt.Errorf("dependency %s: open failed: %w", depName, err)
		}
		sup = daemon.NewDepSupervisor(log)
		sup.Add(depName, dep)
		depCtx, depCancel := context.WithCancel(context.Background())
		readyCh := make(chan struct{}, 1)
		sup.Start(depCtx, depName, func() { readyCh <- struct{}{} }, nil)
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer waitCancel()
		select {
		case <-readyCh:
		case <-waitCtx.Done():
			depCancel()
			sup.Wait()
			return resourceTarget{}, fmt.Errorf("dependency %s: failed to start in time", depName)
		}
		closer = func() {
			sup.Shutdown(depCancel)
		}
	}

	return resourceTarget{
		Adapter:   adapter,
		Config:    daemon.ResourceConfig(name, r, creds, store, sup),
		Cred:      creds[string(r.Connection)],
		Approvals: store,
		Closer:    closer,
	}, nil
}
