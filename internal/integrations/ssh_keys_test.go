package integrations

import (
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEd25519Line(comment string, seed byte) string {
	blob := make([]byte, 0, 4+11+4+32)
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], 11)
	blob = append(blob, n[:]...)
	blob = append(blob, []byte("ssh-ed25519")...)
	binary.BigEndian.PutUint32(n[:], 32)
	blob = append(blob, n[:]...)
	for i := 0; i < 32; i++ {
		blob = append(blob, seed+byte(i))
	}
	line := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
	if comment != "" {
		line += " " + comment
	}
	return line
}

func TestParseSSHPublicKey(t *testing.T) {
	line := testEd25519Line("shafiq@laptop", 7)
	key, err := ParseSSHPublicKey(line)
	if err != nil {
		t.Fatalf("ParseSSHPublicKey: %v", err)
	}
	if key.Type != "ssh-ed25519" || key.Comment != "shafiq@laptop" || !strings.HasPrefix(key.Fingerprint, "SHA256:") || len(key.ID) != 64 {
		t.Errorf("parsed key wrong: %+v", key)
	}
	for _, bad := range []string{
		"",
		"ssh-ed25519",
		"not-a-key AAAA",
		"ssh-ed25519 !!!notbase64!!!",
		"ssh-rsa " + strings.Fields(line)[1],
		"ssh-ed25519 AAAA\nssh-ed25519 BBBB",
	} {
		if _, err := ParseSSHPublicKey(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
	// An option-prefixed authorized_keys line still parses when listing.
	k, ok := parseAuthorizedKeyLine(`from="10.0.0.1",no-agent-forwarding ` + line)
	if !ok || k.Options == "" || k.Comment != "shafiq@laptop" || k.ID != key.ID {
		t.Errorf("option-prefixed line not parsed: %+v ok=%v", k, ok)
	}
}

func TestAuthorizedKeysAddListRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ssh", "authorized_keys")
	line1 := testEd25519Line("one@host", 1)
	line2 := testEd25519Line("two@host", 2)

	k1, err := AddAuthorizedKey(path, line1)
	if err != nil {
		t.Fatalf("add 1: %v", err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("authorized_keys perms wrong: %v %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf(".ssh dir perms wrong: %v %v", fi, err)
	}
	if _, err := AddAuthorizedKey(path, line1); err == nil {
		t.Errorf("duplicate key should be rejected")
	}
	k2, err := AddAuthorizedKey(path, line2)
	if err != nil {
		t.Fatalf("add 2: %v", err)
	}
	keys, exists, err := ReadAuthorizedKeys(path)
	if err != nil || !exists || len(keys) != 2 {
		t.Fatalf("list wrong: %v exists=%v err=%v", keys, exists, err)
	}
	if keys[0].ID != k1.ID || keys[1].ID != k2.ID || keys[0].Comment != "one@host" {
		t.Errorf("keys out of order: %+v", keys)
	}

	// Pre-existing comment lines and unknown lines are preserved on removal.
	raw, _ := os.ReadFile(path)
	_ = os.WriteFile(path, append([]byte("# keep this comment\n"), raw...), 0o600)

	removed, err := RemoveAuthorizedKey(path, k1.ID)
	if err != nil || !removed {
		t.Fatalf("remove k1: %v %v", removed, err)
	}
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), "# keep this comment") {
		t.Errorf("comment line was dropped")
	}
	if strings.Contains(string(after), k1.Key) || !strings.Contains(string(after), k2.Key) {
		t.Errorf("wrong key removed:\n%s", after)
	}
	if removed, _ := RemoveAuthorizedKey(path, k1.ID); removed {
		t.Errorf("removing again should report not found")
	}
}
