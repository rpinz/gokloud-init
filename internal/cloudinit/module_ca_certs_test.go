package cloudinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildCACertsStateSupportsTrustedAndRemoveDefaults(t *testing.T) {
	state, err := buildCACertsState(caCertsConfig{
		RemoveDefaults: boolRef(true),
		Trusted: []string{
			testValidPEM,
			"\n" + testValidPEM + "\n",
		},
	})
	if err != nil {
		t.Fatalf("buildCACertsState() error = %v", err)
	}
	if !state.RemoveDefaults {
		t.Fatalf("state.RemoveDefaults = false, want true")
	}
	bundle := string(state.TrustedBundle)
	if got := strings.Count(bundle, "-----BEGIN CERTIFICATE-----"); got != 1 {
		t.Fatalf("trusted bundle cert count = %d, want 1 after de-dup", got)
	}
	if _, err := parseTrustedCertEntry(bundle, "bundle"); err != nil {
		t.Fatalf("trusted bundle failed PEM parse: %v", err)
	}
}

func TestApplyCACertsPersistsStateWithStrictPermissionsAndIdempotency(t *testing.T) {
	root := t.TempDir()
	opts := Options{StateDir: filepath.Join(root, "state")}
	handler := caCertsHandler{}
	ctx := NewModuleContext(opts, cloudConfigDoc{
		CACerts: &caCertsConfig{
			RemoveDefaults: boolRef(true),
			Trusted:        []string{testValidPEM},
		},
	}, &Result{})
	if err := handler.Apply(ctx); err != nil {
		t.Fatalf("Apply() first run error = %v", err)
	}
	if got := strings.Join(ctx.Result.ModulesApplied, ","); got != moduleCACerts {
		t.Fatalf("first run ModulesApplied = %q, want %q", got, moduleCACerts)
	}
	if _, err := os.Stat(moduleMarkerPath(opts, moduleCACerts)); err != nil {
		t.Fatalf("module done marker missing: %v", err)
	}

	modePath := filepath.Join(opts.StateDir, caCertsStateDir, caCertsModeFile)
	modeRaw, err := os.ReadFile(modePath)
	if err != nil {
		t.Fatalf("ReadFile(remove-defaults): %v", err)
	}
	if got := strings.TrimSpace(string(modeRaw)); got != "true" {
		t.Fatalf("remove-defaults state = %q, want true", got)
	}
	if info, err := os.Stat(modePath); err != nil {
		t.Fatalf("Stat(remove-defaults): %v", err)
	} else if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("remove-defaults mode = %o, want 600", got)
	}

	trustedPath := filepath.Join(opts.StateDir, caCertsStateDir, caCertsPEMFile)
	trustedRaw, err := os.ReadFile(trustedPath)
	if err != nil {
		t.Fatalf("ReadFile(trusted): %v", err)
	}
	if !strings.Contains(string(trustedRaw), "-----BEGIN CERTIFICATE-----") {
		t.Fatalf("trusted bundle missing certificate PEM")
	}
	if info, err := os.Stat(trustedPath); err != nil {
		t.Fatalf("Stat(trusted): %v", err)
	} else if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("trusted mode = %o, want 644", got)
	}

	if err := os.WriteFile(modePath, []byte("sentinel\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(sentinel mode): %v", err)
	}
	if err := os.WriteFile(trustedPath, []byte("sentinel\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(sentinel trusted): %v", err)
	}

	second := NewModuleContext(opts, cloudConfigDoc{
		CACerts: &caCertsConfig{
			RemoveDefaults: boolRef(false),
			Trusted:        []string{testValidPEM},
		},
	}, &Result{})
	if err := handler.Apply(second); err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if len(second.Result.ModulesApplied) != 0 {
		t.Fatalf("second run ModulesApplied = %v, want none", second.Result.ModulesApplied)
	}
	modeRaw, err = os.ReadFile(modePath)
	if err != nil {
		t.Fatalf("ReadFile(remove-defaults second run): %v", err)
	}
	if got := string(modeRaw); got != "sentinel\n" {
		t.Fatalf("remove-defaults after idempotent rerun = %q, want sentinel", got)
	}
	trustedRaw, err = os.ReadFile(trustedPath)
	if err != nil {
		t.Fatalf("ReadFile(trusted second run): %v", err)
	}
	if got := string(trustedRaw); got != "sentinel\n" {
		t.Fatalf("trusted after idempotent rerun = %q, want sentinel", got)
	}
}

func TestParseUserDataRejectsMalformedTrustedCACertificate(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
ca_certs:
  trusted:
    - |
      -----BEGIN CERTIFICATE-----
      Zm9v
      -----END CERTIFICATE-----
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}
	_, err := parseUserData(seed)
	if err == nil {
		t.Fatalf("parseUserData() error = nil, want malformed certificate rejection")
	}
	if !strings.Contains(err.Error(), "ca_certs.trusted[0]: invalid PEM certificate") {
		t.Fatalf("parseUserData() error = %v, want invalid PEM certificate message", err)
	}
}

func TestApplyCACertsRemovesStaleTrustedBundleWhenNoneConfigured(t *testing.T) {
	root := t.TempDir()
	opts := Options{StateDir: filepath.Join(root, "state")}
	trustedPath := filepath.Join(opts.StateDir, caCertsStateDir, caCertsPEMFile)
	if err := os.MkdirAll(filepath.Dir(trustedPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(ca-certs state dir): %v", err)
	}
	if err := os.WriteFile(trustedPath, []byte("stale\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(stale trusted): %v", err)
	}

	ctx := NewModuleContext(opts, cloudConfigDoc{
		CACerts: &caCertsConfig{
			RemoveDefaults: boolRef(false),
		},
	}, &Result{})
	if err := (caCertsHandler{}).Apply(ctx); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got := strings.Join(ctx.Result.ModulesApplied, ","); got != moduleCACerts {
		t.Fatalf("ModulesApplied = %q, want %q", got, moduleCACerts)
	}
	if _, err := os.Stat(trustedPath); !os.IsNotExist(err) {
		t.Fatalf("trusted bundle still exists or stat error unexpected: %v", err)
	}

	modeRaw, err := os.ReadFile(filepath.Join(opts.StateDir, caCertsStateDir, caCertsModeFile))
	if err != nil {
		t.Fatalf("ReadFile(remove-defaults): %v", err)
	}
	if got := strings.TrimSpace(string(modeRaw)); got != "false" {
		t.Fatalf("remove-defaults state = %q, want false", got)
	}
}

func boolRef(v bool) *bool {
	return &v
}
