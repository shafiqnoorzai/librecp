package panel

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

func testSSHKeyLine(comment string, seed byte) string {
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

func TestSSHKeysAPI(t *testing.T) {
	_, c, _ := newFileTestServer(t)
	got := c.expect("GET", "/api/security/ssh-keys", nil, 200)
	if got["exists"] != false || len(arr(got["keys"])) != 0 {
		t.Fatalf("expected empty authorized_keys list: %v", got)
	}
	c.expect("POST", "/api/security/ssh-keys", map[string]any{"public_key": ""}, 400)
	c.expect("POST", "/api/security/ssh-keys", map[string]any{"public_key": "not a key"}, 400)

	line1 := testSSHKeyLine("shafiq@laptop", 1)
	line2 := testSSHKeyLine("backup@ci", 2)
	added := c.expect("POST", "/api/security/ssh-keys", map[string]any{"public_key": line1}, 201)
	key1 := m(added["key"])
	if key1["type"] != "ssh-ed25519" || key1["comment"] != "shafiq@laptop" || !strings.HasPrefix(key1["fingerprint"].(string), "SHA256:") {
		t.Errorf("added key wrong: %v", key1)
	}
	id1 := key1["id"].(string)
	c.expect("POST", "/api/security/ssh-keys", map[string]any{"public_key": line1}, 400)
	c.expect("POST", "/api/security/ssh-keys", map[string]any{"public_key": line2}, 201)

	list := c.expect("GET", "/api/security/ssh-keys", nil, 200)
	if len(arr(list["keys"])) != 2 || list["exists"] != true {
		t.Fatalf("expected 2 keys: %v", list)
	}
	c.expect("DELETE", "/api/security/ssh-keys/short", nil, 400)
	c.expect("DELETE", "/api/security/ssh-keys/"+strings.Repeat("0", 64), nil, 404)
	del := c.expect("DELETE", "/api/security/ssh-keys/"+id1, nil, 200)
	if del["ok"] != true || len(arr(del["keys"])) != 1 {
		t.Errorf("delete response wrong: %v", del)
	}
	list2 := c.expect("GET", "/api/security/ssh-keys", nil, 200)
	keys := arr(list2["keys"])
	if len(keys) != 1 || m(keys[0])["comment"] != "backup@ci" {
		t.Errorf("remaining keys wrong: %v", list2)
	}
	act := c.expect("GET", "/api/activity?q=security.ssh_key", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("ssh key audit entries missing: %v", act["items"])
	}
	// The generated path is used in dry-run tests, never /root/.ssh.
	if p, _ := list["path"].(string); p == "/root/.ssh/authorized_keys" {
		t.Errorf("dry-run server should use a generated authorized_keys path, got %s", p)
	}
	_ = fmt.Sprint(id1)
}
