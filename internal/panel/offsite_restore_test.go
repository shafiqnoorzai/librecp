package panel

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

func TestOffsiteListDownloadAndRestore(t *testing.T) {
	var mu sync.Mutex
	remote := map[string][]byte{}
	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "MKCOL":
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			if !strings.HasPrefix(r.URL.Path, "/dav/vpsdeck/") {
				http.Error(w, "unexpected path", 400)
				return
			}
			remote[strings.TrimPrefix(r.URL.Path, "/dav/vpsdeck/")] = data
			w.WriteHeader(http.StatusCreated)
		case "PROPFIND":
			var b strings.Builder
			b.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`)
			b.WriteString(`<d:response><d:href>/dav/vpsdeck/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat></d:response>`)
			for name, data := range remote {
				fmt.Fprintf(&b, `<d:response><d:href>/dav/vpsdeck/%s</d:href><d:propstat><d:prop><d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>Sat, 26 Dec 2026 12:00:00 GMT</d:getlastmodified><d:resourcetype/></d:prop></d:propstat></d:response>`, name, len(data))
			}
			b.WriteString(`</d:multistatus>`)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(207)
			_, _ = w.Write([]byte(b.String()))
		case http.MethodGet:
			name := strings.TrimPrefix(r.URL.Path, "/dav/vpsdeck/")
			data, ok := remote[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
		default:
			http.Error(w, "method", 405)
		}
	}))
	defer dav.Close()
	_ = xml.Name{}

	srv, c, cfg := newFileTestServer(t)
	// Configure encrypted WebDAV off-site destination.
	c.expect("PUT", "/api/backups/offsite", map[string]any{
		"type": "webdav", "url": dav.URL + "/dav", "user": "u", "password": "p", "prefix": "vpsdeck", "encrypt": true, "passphrase": "offsite-pass",
	}, 200)

	// Create a website backup archive locally, encrypt it and place it on the mock WebDAV.
	root := filepath.Join(cfg.WebRoot, "restore.example.com")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("original content"), 0o644); err != nil {
		t.Fatal(err)
	}
	site, err := srv.store.CreateSite(store.Site{Name: "Restore", Domain: "restore.example.com", Type: "static", RootPath: root, TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := srv.createSiteBackup(site, false)
	if err != nil {
		t.Fatal(err)
	}
	archive, _ := os.ReadFile(filepath.Join(srv.backupsDir(), b.Filename))
	enc, err := integrations.EncryptBackup(archive, "offsite-pass")
	if err != nil {
		t.Fatal(err)
	}
	remoteName := "site-restore.example.com-20261226-120000.tar.gz.enc"
	mu.Lock()
	remote[remoteName] = enc
	mu.Unlock()
	// Also host a panel snapshot (plain tar.gz) to verify staging via offsite restore.
	pb, err := srv.createPanelBackup(false)
	if err != nil {
		t.Fatal(err)
	}
	panelBytes, _ := os.ReadFile(filepath.Join(srv.backupsDir(), pb.Filename))
	panelName := "panel-20261226-120000.tar.gz"
	mu.Lock()
	remote[panelName] = panelBytes
	mu.Unlock()

	// List.
	files := c.expect("GET", "/api/backups/offsite/files", nil, 200)
	arrFiles := arr(files["files"])
	if len(arrFiles) != 2 {
		t.Fatalf("expected 2 remote files, got %v", arrFiles)
	}
	names := map[string]bool{}
	for _, f := range arrFiles {
		names[m(f)["name"].(string)] = true
	}
	if !names[remoteName] || !names[panelName] {
		t.Errorf("remote list missing files: %v", names)
	}
	// Download decrypts on the fly.
	status, data, _ := c.raw("GET", "/api/backups/offsite/download?key="+remoteName, nil, "", nil)
	if status != 200 || string(data) != string(archive) {
		t.Errorf("download status=%d bytes=%d want=%d", status, len(data), len(archive))
	}
	// Restore website from encrypted remote backup.
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("modified content"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.expect("POST", "/api/backups/offsite/restore", map[string]any{"key": remoteName, "confirm": true}, 200)
	if got, _ := os.ReadFile(filepath.Join(root, "index.html")); string(got) != "original content" {
		t.Errorf("site not restored from offsite backup: %q", got)
	}
	// Restore panel snapshot from offsite: staged pending restore + safety snapshot.
	pres := c.expect("POST", "/api/backups/offsite/restore", map[string]any{"key": panelName, "confirm": true}, 200)
	if pres["ok"] != true || pres["kind"] != "panel" || pres["restarting"] != false {
		t.Fatalf("offsite panel restore response wrong: %v", pres)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, store.PendingRestoreFilename)); err != nil {
		t.Errorf("offsite panel restore not staged: %v", err)
	}
	// Confirmation required and unknown filenames rejected.
	c.expect("POST", "/api/backups/offsite/restore", map[string]any{"key": remoteName}, 400)
	mu.Lock()
	remote["random.txt"] = []byte("hello")
	mu.Unlock()
	c.expect("POST", "/api/backups/offsite/restore", map[string]any{"key": "random.txt", "confirm": true}, 422)
	audit := c.expect("GET", "/api/activity?q=backup.offsite_", nil, 200)
	if len(arr(audit["items"])) < 2 {
		t.Errorf("expected offsite restore/download audit entries: %v", audit["items"])
	}
}
