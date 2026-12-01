package credential

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

type CreateDepOptions struct {
	Name              string
	Target            string
	Region            string
	Profile           string
	Document          string
	AcceptFailedCheck bool
	CfgDir            string
	HomeDir           string
	OpenTTY           func() (*os.File, error)
	Backend           secret.SecureStorage
	RunSSOLogin       func(ctx context.Context, profile string, tty *os.File) error
	CheckCredentials  func(ctx context.Context, s awssso.SSOSecret) error
	ServiceStart      func(ctx context.Context, out io.Writer) error
	ContainerRun      func(ctx context.Context) (bool, error)
	Out               io.Writer
	Err               io.Writer
}

func CreateDep(ctx context.Context, opts CreateDepOptions) error {
	if err := validateName(opts.Name); err != nil {
		return err
	}

	cfg, err := loadSAGConfig(opts.CfgDir)
	if err != nil {
		return err
	}

	if _, exists := cfg.Dependencies[opts.Name]; exists {
		return fmt.Errorf("dependency %s: already exists", opts.Name)
	}

	configPath := filepath.Join(opts.HomeDir, ".aws", "config")
	profile, err := awssso.ParseAWSConfig(configPath, opts.Profile)
	if err != nil {
		return err
	}

	if !opts.AcceptFailedCheck && opts.CheckCredentials != nil {
		cacheDir := filepath.Join(opts.HomeDir, ".aws", "sso", "cache")
		startUrl := profile["sso_start_url"]
		ssoSession := profile["sso_session"]
		token, found := awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
		if !found || !ssoTokenUsable(token, time.Now()) {
			if opts.Err != nil {
				fmt.Fprintf(opts.Err, "warn credential check skipped: no usable cached token\n")
			}
		} else {
			ssoSec := awssso.BuildSecret(profile, token)
			if err := opts.CheckCredentials(ctx, ssoSec); err != nil {
				return err
			}
		}
	} else if opts.AcceptFailedCheck {
		if opts.Out != nil {
			fmt.Fprintf(opts.Out, "warn credential check skipped\n")
		}
	}

	if err := addDependencyToYAML(opts.CfgDir, opts.Name, opts.Target, opts.Region, opts.Profile, opts.Document); err != nil {
		return err
	}

	var tty *os.File
	if opts.OpenTTY != nil {
		tty, _ = opts.OpenTTY()
		if tty != nil {
			defer tty.Close()
		}
	}

	refreshOpts := RefreshDepOptions{
		CfgDir:      opts.CfgDir,
		HomeDir:     opts.HomeDir,
		Backend:     opts.Backend,
		RunSSOLogin: opts.RunSSOLogin,
		Out:         opts.Out,
		Err:         opts.Err,
	}
	if err := RefreshDependency(ctx, opts.Name, tty, refreshOpts); err != nil {
		return err
	}

	if opts.ContainerRun != nil && opts.ServiceStart != nil {
		running, err := opts.ContainerRun(ctx)
		if err != nil {
			return err
		}
		if running {
			return opts.ServiceStart(ctx, opts.Out)
		}
	}
	return nil
}

type dependencyYAML struct {
	Kind     string `yaml:"kind"`
	Target   string `yaml:"target"`
	Region   string `yaml:"region"`
	Profile  string `yaml:"profile"`
	Document string `yaml:"document,omitempty"`
}

func addDependencyToYAML(cfgDir, name, target, region, profile, document string) error {
	sagYaml := filepath.Join(cfgDir, "sag.yaml")
	data, err := os.ReadFile(sagYaml)
	if err != nil {
		return fmt.Errorf("read sag.yaml: %w", err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse sag.yaml: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("sag.yaml: unexpected structure")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("sag.yaml: root is not a mapping")
	}

	dep := dependencyYAML{
		Kind:     "aws-ssm",
		Target:   target,
		Region:   region,
		Profile:  profile,
		Document: document,
	}
	var depNode yaml.Node
	if err := depNode.Encode(dep); err != nil {
		return fmt.Errorf("encode dependency: %w", err)
	}

	if err := setMappingKey(root, "dependencies", name, &depNode); err != nil {
		if err2 := ensureDepsSection(root, name, &depNode); err2 != nil {
			return fmt.Errorf("add dependency: %w", err2)
		}
	}

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("marshal sag.yaml: %w", err)
	}

	if _, err := config.Parse(out); err != nil {
		return fmt.Errorf("validate sag.yaml: %w", err)
	}

	tmp := sagYaml + ".new"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return fmt.Errorf("write sag.yaml.new: %w", err)
	}
	if err := os.Rename(tmp, sagYaml); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename sag.yaml.new: %w", err)
	}
	return nil
}

func ensureDepsSection(root *yaml.Node, name string, value *yaml.Node) error {
	depsMapNode := &yaml.Node{
		Kind:    yaml.MappingNode,
		Tag:     "!!map",
		Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, value},
	}
	depsKeyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "dependencies"}
	root.Content = append(root.Content, depsKeyNode, depsMapNode)
	return nil
}
