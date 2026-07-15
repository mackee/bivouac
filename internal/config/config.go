// Package config loads bivouac's user configuration file, written in
// Jsonnet so it can pull values in from the environment (env/must_env) and
// from Terraform state (tfstate) rather than hardcoding them -- the same
// pattern ecspresso/lambroll use for their own Jsonnet configs.
package config

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	jsonnet "github.com/google/go-jsonnet"
	"github.com/google/go-jsonnet/ast"

	"github.com/fujiwara/tfstate-lookup/tfstate"
)

// Config holds the settings bivouac needs to talk to AWS Lambda MicroVMs.
type Config struct {
	Region           string `json:"region"`
	BuildBucket      string `json:"build_bucket"`
	BuildRoleArn     string `json:"build_role_arn"`
	ExecutionRoleArn string `json:"execution_role_arn"`
	BaseImageArn     string `json:"base_image_arn"`

	// SessionEnv is injected as `export KEY="VALUE"` at the start of every
	// SHELL_INGRESS session bivouac opens (both `attach` and the aqua/mise
	// provisioning session in `run`), since that shell does not appear to
	// inherit the MicroVM image's own Docker ENV settings. Values may
	// reference other shell variables (e.g. "$HOME/.local/bin:$PATH") --
	// they're expanded by the remote shell, not by bivouac. This has no
	// bivouac-specific default; if your image relies on aqua/mise or
	// anything else needing a PATH addition, set it here (see
	// config.example.jsonnet) rather than expecting bivouac to know about it.
	SessionEnv map[string]string `json:"session_env"`

	// AttachShell, if set, is exec'd (e.g. "bash --login") at the end of the
	// SHELL_INGRESS session bootstrap, after SessionEnv is applied but
	// exec inherits the exported environment, so this doesn't lose it.
	// Running it as a login shell means it goes through the shell's own
	// startup files (/etc/profile, ~/.bash_profile for bash), which is a
	// second, standard place to configure a session's environment beyond
	// SessionEnv. Leave unset to skip this and stay in whatever shell
	// SHELL_INGRESS itself started.
	AttachShell string `json:"attach_shell"`
}

// tfstateLocEnvVar names the environment variable pointing at the Terraform
// state to expose through the config's tfstate() native function. It accepts
// anything tfstate-lookup does: a local path, or an s3://, gs://, azurerm://
// or Terraform Cloud/Enterprise "remote" URL.
const tfstateLocEnvVar = "BIVOUAC_TFSTATE"

// DefaultPath returns the default config file location, $XDG_CONFIG_HOME/bivouac/config.jsonnet
// falling back to ~/.bivouac/config.jsonnet.
func DefaultPath() (string, error) {
	if dir := os.Getenv("BIVOUAC_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "config.jsonnet"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".bivouac", "config.jsonnet"), nil
}

// Load evaluates the Jsonnet config file at path (DefaultPath if empty) and
// decodes its result into a Config.
func Load(ctx context.Context, path string) (*Config, error) {
	if path == "" {
		p, err := DefaultPath()
		if err != nil {
			return nil, err
		}
		path = p
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("config file not found at %s: run with a config file that sets region/build_bucket/build_role_arn (see README and config.example.jsonnet)", path)
		}
		return nil, fmt.Errorf("stat config file %s: %w", path, err)
	}

	vm := jsonnet.MakeVM()
	for _, f := range nativeFuncs(ctx) {
		vm.NativeFunction(f)
	}

	out, err := vm.EvaluateFile(path)
	if err != nil {
		return nil, fmt.Errorf("evaluate jsonnet config %s: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		return nil, fmt.Errorf("config %s did not evaluate to a JSON object matching the expected schema: %w", path, err)
	}

	if cfg.Region == "" {
		return nil, fmt.Errorf("config file %s: region is required", path)
	}

	return &cfg, nil
}

// nativeFuncs assembles the Jsonnet native functions available to a config
// file: env/must_env for environment variables, and tfstate for Terraform
// state lookups (only functional if BIVOUAC_TFSTATE is set).
func nativeFuncs(ctx context.Context) []*jsonnet.NativeFunction {
	funcs := []*jsonnet.NativeFunction{
		{
			Name:   "env",
			Params: ast.Identifiers{"name", "default"},
			Func: func(args []interface{}) (interface{}, error) {
				name, _ := args[0].(string)
				if v, ok := os.LookupEnv(name); ok {
					return v, nil
				}
				return args[1], nil
			},
		},
		{
			Name:   "must_env",
			Params: ast.Identifiers{"name"},
			Func: func(args []interface{}) (interface{}, error) {
				name, _ := args[0].(string)
				v, ok := os.LookupEnv(name)
				if !ok {
					return nil, fmt.Errorf("environment variable %q is not set", name)
				}
				return v, nil
			},
		},
	}

	loc := os.Getenv(tfstateLocEnvVar)
	if loc == "" {
		funcs = append(funcs, &jsonnet.NativeFunction{
			Name:   "tfstate",
			Params: ast.Identifiers{"address"},
			Func: func(args []interface{}) (interface{}, error) {
				return nil, fmt.Errorf("tfstate(%q) requires %s to point at a terraform state (local path, or s3://, gs://, azurerm:// or remote:// URL)", args[0], tfstateLocEnvVar)
			},
		})
		return funcs
	}

	tfFuncs, err := tfstate.JsonnetNativeFuncs(ctx, "", loc)
	if err != nil {
		// Defer the error to first use of tfstate() rather than failing every
		// config load (including ones that don't call tfstate() at all).
		loadErr := fmt.Errorf("read tfstate from %s (%s): %w", loc, tfstateLocEnvVar, err)
		funcs = append(funcs, &jsonnet.NativeFunction{
			Name:   "tfstate",
			Params: ast.Identifiers{"address"},
			Func: func(args []interface{}) (interface{}, error) {
				return nil, loadErr
			},
		})
		return funcs
	}

	return append(funcs, tfFuncs...)
}
