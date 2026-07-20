package cloudinit

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type caCertsHandler struct{}

type caCertsState struct {
	RemoveDefaults bool
	TrustedBundle  []byte
}

func (caCertsHandler) Name() string {
	return moduleCACerts
}

func (caCertsHandler) Stage() moduleStage {
	return moduleStageConfig
}

func (caCertsHandler) Apply(ctx *ModuleContext) error {
	if ctx.Doc.CACerts == nil {
		return nil
	}
	done, err := ctx.IsModuleDone(moduleCACerts)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	state, err := buildCACertsState(*ctx.Doc.CACerts)
	if err != nil {
		return err
	}
	if err := persistCACertsState(ctx.Options, state); err != nil {
		return err
	}
	if err := ctx.MarkModuleDone(moduleCACerts); err != nil {
		return err
	}
	ctx.RecordModuleApplied(moduleCACerts)
	return nil
}

func buildCACertsState(cfg caCertsConfig) (caCertsState, error) {
	var bundle bytes.Buffer
	seen := map[[sha256.Size]byte]struct{}{}
	for i, entry := range cfg.Trusted {
		path := fmt.Sprintf("ca_certs.trusted[%d]", i)
		certs, err := parseTrustedCertEntry(entry, path)
		if err != nil {
			return caCertsState{}, err
		}
		for _, cert := range certs {
			sum := sha256.Sum256(cert.Raw)
			if _, ok := seen[sum]; ok {
				continue
			}
			seen[sum] = struct{}{}
			if _, err := bundle.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})); err != nil {
				return caCertsState{}, err
			}
		}
	}
	return caCertsState{
		RemoveDefaults: boolValue(cfg.RemoveDefaults),
		TrustedBundle:  bundle.Bytes(),
	}, nil
}

func parseTrustedCertEntry(raw, path string) ([]*x509.Certificate, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%s: certificate must be non-empty", path)
	}
	remaining := []byte(trimmed)
	certs := make([]*x509.Certificate, 0, 1)
	for len(bytes.TrimSpace(remaining)) > 0 {
		block, rest := pem.Decode(remaining)
		if block == nil {
			return nil, fmt.Errorf("%s: invalid PEM certificate", path)
		}
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("%s: invalid PEM certificate", path)
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid PEM certificate", path)
		}
		certs = append(certs, cert)
		remaining = rest
	}
	if len(certs) == 0 {
		return nil, fmt.Errorf("%s: invalid PEM certificate", path)
	}
	return certs, nil
}

func persistCACertsState(opts Options, state caCertsState) error {
	stateDir := filepath.Join(opts.StateDir, caCertsStateDir)
	if err := writeFileAtomic(filepath.Join(stateDir, caCertsModeFile), []byte(strconv.FormatBool(state.RemoveDefaults)+"\n"), 0o600); err != nil {
		return err
	}
	pemPath := filepath.Join(stateDir, caCertsPEMFile)
	if len(state.TrustedBundle) == 0 {
		if err := os.Remove(pemPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeFileAtomic(pemPath, state.TrustedBundle, 0o644)
}
