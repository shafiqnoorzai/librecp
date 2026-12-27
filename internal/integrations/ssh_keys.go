package integrations

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SSHKey is one entry in an authorized_keys file.
type SSHKey struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Comment     string `json:"comment,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Key         string `json:"key"`
	Options     string `json:"options,omitempty"`
	Line        int    `json:"line"`
}

var sshKeyTypes = map[string]bool{
	"ssh-ed25519":                        true,
	"ssh-rsa":                            true,
	"ecdsa-sha2-nistp256":                true,
	"ecdsa-sha2-nistp384":                true,
	"ecdsa-sha2-nistp521":                true,
	"sk-ssh-ed25519@openssh.com":         true,
	"sk-ecdsa-sha2-nistp256@openssh.com": true,
	"ssh-dss":                            true,
}

func sshKeyID(blob []byte) string {
	sum := sha256.Sum256(blob)
	return hex.EncodeToString(sum[:])
}

func sshFingerprint(blob []byte) string {
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

func sshBlobType(blob []byte) (string, error) {
	if len(blob) < 4 {
		return "", errors.New("key data is too short")
	}
	n := int(binary.BigEndian.Uint32(blob[:4]))
	if n <= 0 || 4+n > len(blob) {
		return "", errors.New("key data is malformed")
	}
	return string(blob[4 : 4+n]), nil
}

// ParseSSHPublicKey validates a pasted public key line ("<type> <base64> [comment]").
func ParseSSHPublicKey(line string) (SSHKey, error) {
	if strings.ContainsAny(line, "\r\n") {
		return SSHKey{}, errors.New("paste a single public key line")
	}
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) < 2 {
		return SSHKey{}, errors.New("expected a public key in the form: ssh-ed25519 AAAA… comment")
	}
	keyType := fields[0]
	if !sshKeyTypes[keyType] {
		return SSHKey{}, fmt.Errorf("%q is not a supported SSH key type (use ssh-ed25519, ssh-rsa or ecdsa-sha2-…)", keyType)
	}
	blob, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil || len(blob) == 0 {
		return SSHKey{}, errors.New("the key data is not valid base64")
	}
	bt, err := sshBlobType(blob)
	if err != nil {
		return SSHKey{}, err
	}
	if bt != keyType {
		return SSHKey{}, errors.New("the key type does not match the key data")
	}
	return SSHKey{
		ID:          sshKeyID(blob),
		Type:        keyType,
		Comment:     strings.Join(fields[2:], " "),
		Fingerprint: sshFingerprint(blob),
		Key:         fields[1],
	}, nil
}

// parseAuthorizedKeyLine parses one authorized_keys line (options allowed).
func parseAuthorizedKeyLine(line string) (SSHKey, bool) {
	fields := strings.Fields(line)
	idx := -1
	for i, f := range fields {
		if sshKeyTypes[f] {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(fields) {
		return SSHKey{}, false
	}
	blob, err := base64.StdEncoding.DecodeString(fields[idx+1])
	if err != nil || len(blob) == 0 {
		return SSHKey{}, false
	}
	k := SSHKey{
		ID:          sshKeyID(blob),
		Type:        fields[idx],
		Comment:     strings.Join(fields[idx+2:], " "),
		Fingerprint: sshFingerprint(blob),
		Key:         fields[idx+1],
	}
	if idx > 0 {
		k.Options = strings.Join(fields[:idx], " ")
	}
	return k, true
}

func authorizedKeyLines(content string) []string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	out := []string{}
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		out = append(out, l)
	}
	return out
}

// ReadAuthorizedKeys lists the keys in an authorized_keys file.
func ReadAuthorizedKeys(path string) ([]SSHKey, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []SSHKey{}, false, nil
		}
		return nil, false, err
	}
	keys := []SSHKey{}
	for i, line := range authorizedKeyLines(string(data)) {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if k, ok := parseAuthorizedKeyLine(line); ok {
			k.Line = i + 1
			keys = append(keys, k)
		}
	}
	return keys, true, nil
}

func writeAuthorizedKeys(path string, lines []string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	content := ""
	if len(lines) > 0 {
		content = strings.Join(lines, "\n") + "\n"
	}
	tmp, err := os.CreateTemp(dir, ".authorized_keys-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// AddAuthorizedKey validates and appends a public key to an authorized_keys file.
func AddAuthorizedKey(path, line string) (SSHKey, error) {
	key, err := ParseSSHPublicKey(line)
	if err != nil {
		return SSHKey{}, err
	}
	data, rerr := os.ReadFile(path)
	if rerr != nil && !os.IsNotExist(rerr) {
		return SSHKey{}, rerr
	}
	lines := authorizedKeyLines(string(data))
	for _, l := range lines {
		if existing, ok := parseAuthorizedKeyLine(l); ok && existing.ID == key.ID {
			return SSHKey{}, errors.New("this key is already in authorized_keys")
		}
	}
	normalized := key.Type + " " + key.Key
	if key.Comment != "" {
		normalized += " " + key.Comment
	}
	lines = append(lines, normalized)
	if err := writeAuthorizedKeys(path, lines); err != nil {
		return SSHKey{}, err
	}
	key.Line = len(lines)
	return key, nil
}

// RemoveAuthorizedKey deletes the key with the given ID from an authorized_keys file.
func RemoveAuthorizedKey(path, id string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	lines := authorizedKeyLines(string(data))
	kept := make([]string, 0, len(lines))
	removed := false
	for _, l := range lines {
		if !removed && !strings.HasPrefix(strings.TrimSpace(l), "#") {
			if k, ok := parseAuthorizedKeyLine(l); ok && k.ID == id {
				removed = true
				continue
			}
		}
		kept = append(kept, l)
	}
	if !removed {
		return false, nil
	}
	if err := writeAuthorizedKeys(path, kept); err != nil {
		return false, err
	}
	return true, nil
}
