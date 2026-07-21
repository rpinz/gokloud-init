package cloudinit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

func parseUserData(seedDir string) (*cloudConfigDoc, error) {
	userDataPath := filepath.Join(seedDir, "user-data")
	raw, err := os.ReadFile(userDataPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", userDataPath, err)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("parse %s: %w", userDataPath, err)
	}
	if err := validateCloudConfigBoundaries(&root); err != nil {
		return nil, fmt.Errorf("validate %s: %w", userDataPath, err)
	}
	var doc cloudConfigDoc
	if err := root.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", userDataPath, err)
	}
	return &doc, nil
}

func validateCloudConfigBoundaries(root *yaml.Node) error {
	doc := root
	if root != nil && root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil
		}
		doc = root.Content[0]
	}
	if doc == nil || doc.Kind == 0 {
		return nil
	}
	if doc.Kind != yaml.MappingNode {
		return errors.New("cloud-config must be a YAML mapping")
	}
	if node := mappingValue(doc, "ssh_authorized_keys"); node != nil {
		if err := validateSSHAuthorizedKeysNode(node, "ssh_authorized_keys"); err != nil {
			return err
		}
	}
	if node := mappingValue(doc, "ssh"); node != nil {
		if err := validateSSHSubsetNode(node); err != nil {
			return err
		}
	}
	if node := mappingValue(doc, "users"); node != nil {
		if err := validateUsersSubsetNode(node); err != nil {
			return err
		}
	}
	if node := mappingValue(doc, "storage"); node != nil {
		if err := validateStorageSubsetNode(node); err != nil {
			return err
		}
	}
	if node := mappingValue(doc, "mounts"); node != nil {
		if err := validateMountsSubsetNode(node); err != nil {
			return err
		}
	}
	if node := mappingValue(doc, "timezone"); node != nil {
		if err := validateTimezoneNode(node); err != nil {
			return err
		}
	}
	if node := mappingValue(doc, "ca_certs"); node != nil {
		if err := validateCACertsNode(node); err != nil {
			return err
		}
	}
	if node := mappingValue(doc, "power_state_change"); node != nil {
		if err := validatePowerStateChangeNode(node); err != nil {
			return err
		}
	}
	return nil
}

func validateSSHAuthorizedKeysNode(node *yaml.Node, path string) error {
	if node.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s: unsupported form, expected a list of SSH public keys", path)
	}
	for i, keyNode := range node.Content {
		if keyNode.Kind != yaml.ScalarNode {
			return fmt.Errorf("%s[%d]: unsupported form, expected string SSH key", path, i)
		}
		key := strings.TrimSpace(keyNode.Value)
		if key == "" {
			return fmt.Errorf("%s[%d]: key must be non-empty", path, i)
		}
		if strings.ContainsAny(key, "\r\n") {
			return fmt.Errorf("%s[%d]: key must be single-line", path, i)
		}
	}
	return nil
}

func validateSSHSubsetNode(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("ssh: unsupported form, expected mapping")
	}
	allowed := map[string]struct{}{
		"enabled": {},
	}
	if err := rejectUnsupportedFields(node, "ssh", allowed); err != nil {
		return err
	}
	enabledNode := mappingValue(node, "enabled")
	if enabledNode == nil {
		return nil
	}
	var enabled bool
	if err := enabledNode.Decode(&enabled); err != nil {
		return errors.New("ssh.enabled: must be boolean")
	}
	return nil
}

func validateUsersSubsetNode(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		return errors.New("users: unsupported form, expected a list of user mappings")
	}
	allowed := map[string]struct{}{
		"name":                {},
		"ssh_authorized_keys": {},
	}
	seen := map[string]struct{}{}
	for i, userNode := range node.Content {
		path := fmt.Sprintf("users[%d]", i)
		if userNode.Kind == yaml.ScalarNode {
			if strings.EqualFold(strings.TrimSpace(userNode.Value), "default") {
				continue
			}
			return fmt.Errorf("%s: unsupported scalar user %q", path, strings.TrimSpace(userNode.Value))
		}
		if userNode.Kind != yaml.MappingNode {
			return fmt.Errorf("%s: unsupported form, expected mapping with name and optional ssh_authorized_keys", path)
		}
		if err := rejectUnsupportedFields(userNode, path, allowed); err != nil {
			return err
		}
		nameNode := mappingValue(userNode, "name")
		if nameNode == nil || nameNode.Kind != yaml.ScalarNode {
			return fmt.Errorf("%s.name: required and must be a string", path)
		}
		name := strings.TrimSpace(nameNode.Value)
		if err := validateTargetUserName(name, path+".name"); err != nil {
			return err
		}
		if _, exists := seen[name]; exists {
			return fmt.Errorf("%s.name: duplicate user %q", path, name)
		}
		seen[name] = struct{}{}
		if keysNode := mappingValue(userNode, "ssh_authorized_keys"); keysNode != nil {
			if err := validateSSHAuthorizedKeysNode(keysNode, path+".ssh_authorized_keys"); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateStorageSubsetNode(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("storage: unsupported form, expected mapping")
	}
	topAllowed := map[string]struct{}{
		"version": {},
		"config":  {},
	}
	if err := rejectUnsupportedFields(node, "storage", topAllowed); err != nil {
		return err
	}
	if versionNode := mappingValue(node, "version"); versionNode != nil {
		version, err := parseIntScalar(versionNode, "storage.version")
		if err != nil {
			return err
		}
		if version != 1 {
			return fmt.Errorf("storage.version: unsupported value %d (only 1 is supported)", version)
		}
	}
	configNode := mappingValue(node, "config")
	if configNode == nil {
		return nil
	}
	if configNode.Kind != yaml.SequenceNode {
		return errors.New("storage.config: unsupported form, expected list")
	}
	itemAllowed := map[string]struct{}{
		"id":      {},
		"type":    {},
		"path":    {},
		"device":  {},
		"volume":  {},
		"fstype":  {},
		"label":   {},
		"options": {},
	}
	for i, itemNode := range configNode.Content {
		path := fmt.Sprintf("storage.config[%d]", i)
		if itemNode.Kind != yaml.MappingNode {
			return fmt.Errorf("%s: unsupported form, expected mapping", path)
		}
		if err := rejectUnsupportedFields(itemNode, path, itemAllowed); err != nil {
			return err
		}
		typNode := mappingValue(itemNode, "type")
		if typNode == nil || typNode.Kind != yaml.ScalarNode {
			return fmt.Errorf("%s.type: required and must be a string", path)
		}
		typ := strings.TrimSpace(typNode.Value)
		switch typ {
		case "disk":
			if err := requireScalarField(itemNode, path, "id"); err != nil {
				return err
			}
			if err := requireScalarField(itemNode, path, "path"); err != nil {
				return err
			}
		case "partition":
			if err := requireScalarField(itemNode, path, "id"); err != nil {
				return err
			}
			if err := requireScalarField(itemNode, path, "device"); err != nil {
				return err
			}
		case "format":
			if err := requireScalarField(itemNode, path, "id"); err != nil {
				return err
			}
			if err := requireScalarField(itemNode, path, "volume"); err != nil {
				return err
			}
			if err := requireScalarField(itemNode, path, "fstype"); err != nil {
				return err
			}
		case "mount":
			if err := requireScalarField(itemNode, path, "id"); err != nil {
				return err
			}
			if err := requireScalarField(itemNode, path, "path"); err != nil {
				return err
			}
			if err := requireScalarField(itemNode, path, "device"); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s.type: unsupported value %q (supported: disk, partition, format, mount)", path, typ)
		}
	}
	return nil
}

func validateMountsSubsetNode(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		return errors.New("mounts: unsupported form, expected list")
	}
	for i, mountNode := range node.Content {
		path := fmt.Sprintf("mounts[%d]", i)
		if mountNode.Kind != yaml.SequenceNode {
			return fmt.Errorf("%s: unsupported form, expected list entry like [source, target, fstype, options, freq, passno]", path)
		}
		if len(mountNode.Content) < 2 || len(mountNode.Content) > 6 {
			return fmt.Errorf("%s: unsupported form, expected 2 to 6 fields", path)
		}
		for j := 0; j < len(mountNode.Content) && j < 4; j++ {
			part := mountNode.Content[j]
			if part.Kind != yaml.ScalarNode {
				return fmt.Errorf("%s[%d]: unsupported form, expected string", path, j)
			}
			if j <= 1 && strings.TrimSpace(part.Value) == "" {
				return fmt.Errorf("%s[%d]: value must be non-empty", path, j)
			}
			switch j {
			case 0:
				if _, err := normalizeMountSource(part.Value, fmt.Sprintf("%s[%d]", path, j)); err != nil {
					return err
				}
			case 1:
				if _, err := normalizeMountTarget(part.Value, fmt.Sprintf("%s[%d]", path, j)); err != nil {
					return err
				}
			case 3:
				if _, err := parseMountOptions(part.Value, fmt.Sprintf("%s[%d]", path, j)); err != nil {
					return err
				}
			}
		}
		for j := 4; j < len(mountNode.Content); j++ {
			value, err := parseIntScalar(mountNode.Content[j], fmt.Sprintf("%s[%d]", path, j))
			if err != nil {
				return err
			}
			if value < 0 {
				return fmt.Errorf("%s[%d]: must be >= 0", path, j)
			}
			if j == 5 && value > 2 {
				return fmt.Errorf("%s[%d]: must be <= 2", path, j)
			}
		}
	}
	return nil
}

func validateTimezoneNode(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return errors.New("timezone: unsupported form, expected string")
	}
	_, err := normalizeTimezone(node.Value)
	return err
}

func validateCACertsNode(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("ca_certs: unsupported form, expected mapping")
	}
	allowed := map[string]struct{}{
		"remove_defaults": {},
		"trusted":         {},
	}
	if err := rejectUnsupportedFields(node, "ca_certs", allowed); err != nil {
		return err
	}
	if removeDefaults := mappingValue(node, "remove_defaults"); removeDefaults != nil {
		var value bool
		if err := removeDefaults.Decode(&value); err != nil {
			return fmt.Errorf("ca_certs.remove_defaults: must be boolean")
		}
	}
	trustedNode := mappingValue(node, "trusted")
	if trustedNode == nil {
		return nil
	}
	if trustedNode.Kind != yaml.SequenceNode {
		return errors.New("ca_certs.trusted: unsupported form, expected list of PEM certificates")
	}
	for i, certNode := range trustedNode.Content {
		path := fmt.Sprintf("ca_certs.trusted[%d]", i)
		if certNode.Kind != yaml.ScalarNode {
			return fmt.Errorf("%s: unsupported form, expected PEM string", path)
		}
		if _, err := parseTrustedCertEntry(certNode.Value, path); err != nil {
			return err
		}
	}
	return nil
}

func validatePowerStateChangeNode(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("power_state_change: unsupported form, expected mapping")
	}
	allowed := map[string]struct{}{
		"mode":    {},
		"timeout": {},
		"delay":   {},
	}
	if err := rejectUnsupportedFields(node, "power_state_change", allowed); err != nil {
		return err
	}
	modeNode := mappingValue(node, "mode")
	if modeNode == nil || modeNode.Kind != yaml.ScalarNode {
		return errors.New("power_state_change.mode: required and must be a string")
	}
	mode := strings.TrimSpace(modeNode.Value)
	switch mode {
	case "poweroff", "halt", "reboot":
	default:
		return fmt.Errorf("power_state_change.mode: unsupported value %q (supported: poweroff, halt, reboot)", mode)
	}
	if timeoutNode := mappingValue(node, "timeout"); timeoutNode != nil {
		value, err := parseIntScalar(timeoutNode, "power_state_change.timeout")
		if err != nil {
			return err
		}
		if value < 0 {
			return errors.New("power_state_change.timeout: must be >= 0")
		}
	}
	if delayNode := mappingValue(node, "delay"); delayNode != nil {
		if delayNode.Kind != yaml.ScalarNode {
			return errors.New("power_state_change.delay: unsupported form, expected scalar")
		}
		delay := strings.TrimSpace(delayNode.Value)
		if delay == "" {
			return errors.New("power_state_change.delay: must be non-empty")
		}
		if delay == "now" {
			return nil
		}
		if strings.HasPrefix(delay, "+") {
			if len(delay) == 1 {
				return errors.New("power_state_change.delay: unsupported value (use now, non-negative integer seconds, or +minutes)")
			}
			minutes, err := strconv.Atoi(delay[1:])
			if err != nil || minutes < 0 {
				return errors.New("power_state_change.delay: unsupported value (use now, non-negative integer seconds, or +minutes)")
			}
			return nil
		}
		value, err := strconv.Atoi(delay)
		if err != nil {
			return errors.New("power_state_change.delay: unsupported value (use now, non-negative integer seconds, or +minutes)")
		}
		if value < 0 {
			return errors.New("power_state_change.delay: must be >= 0")
		}
	}
	return nil
}

func validateTargetUserName(name, path string) error {
	if name == "" {
		return fmt.Errorf("%s: must be non-empty", path)
	}
	if strings.ContainsAny(name, " \t\r\n:") {
		return fmt.Errorf("%s: contains unsupported characters", path)
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("%s: cannot start with '-'", path)
	}
	return nil
}

func parseIntScalar(node *yaml.Node, path string) (int, error) {
	if node.Kind != yaml.ScalarNode {
		return 0, fmt.Errorf("%s: unsupported form, expected integer scalar", path)
	}
	value, err := strconv.Atoi(strings.TrimSpace(node.Value))
	if err != nil {
		return 0, fmt.Errorf("%s: unsupported form, expected integer scalar", path)
	}
	return value, nil
}

func requireScalarField(node *yaml.Node, path, field string) error {
	fieldNode := mappingValue(node, field)
	if fieldNode == nil || fieldNode.Kind != yaml.ScalarNode || strings.TrimSpace(fieldNode.Value) == "" {
		return fmt.Errorf("%s.%s: required and must be a non-empty string", path, field)
	}
	return nil
}

func rejectUnsupportedFields(node *yaml.Node, path string, allowed map[string]struct{}) error {
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i].Value
		if _, ok := allowed[key]; ok {
			continue
		}
		return fmt.Errorf("%s: unsupported field %q (supported: %s)", path, key, strings.Join(sortedKeys(allowed), ", "))
	}
	return nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func sortedKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
