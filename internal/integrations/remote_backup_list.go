package integrations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RemoteBackupFile is one backup object found at the off-site destination.
type RemoteBackupFile struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified,omitempty"`
}

func validRemoteKey(k string) bool {
	if k == "" || len(k) > 512 || strings.HasPrefix(k, "/") || strings.Contains(k, "..") || strings.ContainsAny(k, "\r\n\x00") {
		return false
	}
	return true
}

func isBackupFilename(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".tar.gz") || strings.HasSuffix(n, ".sql") || strings.HasSuffix(n, ".tar.gz.enc") || strings.HasSuffix(n, ".sql.enc")
}

type davMultistatus struct {
	Responses []struct {
		Href     string `xml:"href"`
		Propstat []struct {
			Prop struct {
				ContentLength string `xml:"getcontentlength"`
				LastModified  string `xml:"getlastmodified"`
				ResourceType  struct {
					Collection *struct{} `xml:"collection"`
				} `xml:"resourcetype"`
			} `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

// ListRemoteBackups lists backup objects under the configured prefix.
func ListRemoteBackups(ctx context.Context, client *http.Client, cfg RemoteConfig) ([]RemoteBackupFile, error) {
	if err := ValidateRemoteConfig(RemoteConfig{Type: cfg.Type, URL: cfg.URL, User: cfg.User, Password: cfg.Password, Bucket: cfg.Bucket, Region: cfg.Region, AccessKey: cfg.AccessKey, SecretKey: cfg.SecretKey}); err != nil {
		return nil, err
	}
	client = remoteClient(client)
	out := []RemoteBackupFile{}
	switch strings.ToLower(cfg.Type) {
	case "webdav":
		base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
		target := base + "/" + encodePathSegments(strings.Split(cfg.prefix(), "/"))
		body := `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:getcontentlength/><d:getlastmodified/><d:resourcetype/></d:prop></d:propfind>`
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", target, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.SetBasicAuth(cfg.User, cfg.Password)
		req.Header.Set("Depth", "1")
		req.Header.Set("Content-Type", "application/xml")
		req.Header.Set("User-Agent", "LibreCP-backup")
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("WebDAV list failed: %w", err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode == 404 {
			return out, nil
		}
		if resp.StatusCode != 207 && resp.StatusCode != 200 {
			return nil, fmt.Errorf("WebDAV list returned HTTP %d", resp.StatusCode)
		}
		var ms davMultistatus
		if err := xml.Unmarshal(raw, &ms); err != nil {
			return nil, fmt.Errorf("WebDAV list parse error: %w", err)
		}
		for _, r := range ms.Responses {
			if len(r.Propstat) == 0 {
				continue
			}
			p := r.Propstat[0].Prop
			if p.ResourceType.Collection != nil || strings.HasSuffix(r.Href, "/") {
				continue
			}
			href := strings.TrimRight(r.Href, "/")
			name, _ := url.PathUnescape(path.Base(href))
			if !isBackupFilename(name) {
				continue
			}
			size, _ := strconv.ParseInt(strings.TrimSpace(p.ContentLength), 10, 64)
			out = append(out, RemoteBackupFile{Key: name, Name: name, Size: size, Modified: strings.TrimSpace(p.LastModified)})
		}
	case "s3":
		q := url.Values{}
		q.Set("list-type", "2")
		q.Set("prefix", cfg.prefix()+"/")
		status, raw, err := s3Request(ctx, client, cfg, http.MethodGet, "/"+strings.Trim(cfg.Bucket, "/"), q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		if status == 404 {
			return out, nil
		}
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("S3 list returned HTTP %d: %s", status, s3ErrorMessage(raw))
		}
		var res struct {
			Contents []struct {
				Key          string `xml:"Key"`
				Size         int64  `xml:"Size"`
				LastModified string `xml:"LastModified"`
			} `xml:"Contents"`
		}
		if err := xml.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("S3 list parse error: %w", err)
		}
		prefix := cfg.prefix() + "/"
		for _, o := range res.Contents {
			if !strings.HasPrefix(o.Key, prefix) || strings.HasSuffix(o.Key, "/") {
				continue
			}
			rel := strings.TrimPrefix(o.Key, prefix)
			if strings.Contains(rel, "/") || !isBackupFilename(rel) {
				continue
			}
			out = append(out, RemoteBackupFile{Key: rel, Name: rel, Size: o.Size, Modified: o.LastModified})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// DownloadRemoteBackup downloads and decrypts (when .enc) one remote backup.
func DownloadRemoteBackup(ctx context.Context, client *http.Client, cfg RemoteConfig, key string) (string, []byte, error) {
	if !validRemoteKey(key) {
		return "", nil, fmt.Errorf("invalid backup key")
	}
	client = remoteClient(client)
	fullKey := cfg.prefix() + "/" + key
	var data []byte
	switch strings.ToLower(cfg.Type) {
	case "webdav":
		base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
		target := base + "/" + encodePathSegments(strings.Split(fullKey, "/"))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return "", nil, err
		}
		req.SetBasicAuth(cfg.User, cfg.Password)
		req.Header.Set("User-Agent", "LibreCP-backup")
		resp, err := client.Do(req)
		if err != nil {
			return "", nil, fmt.Errorf("WebDAV download failed: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return "", nil, fmt.Errorf("WebDAV download returned HTTP %d", resp.StatusCode)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, 2<<30))
		if err != nil {
			return "", nil, err
		}
	case "s3":
		status, raw, err := s3Request(ctx, client, cfg, http.MethodGet, "/"+encodePathSegments(append([]string{strings.Trim(cfg.Bucket, "/")}, strings.Split(fullKey, "/")...)), "", nil)
		if err != nil {
			return "", nil, err
		}
		if status != 200 {
			return "", nil, fmt.Errorf("S3 download returned HTTP %d: %s", status, s3ErrorMessage(raw))
		}
		data = raw
	default:
		return "", nil, fmt.Errorf("unsupported remote backup type")
	}
	name := path.Base(key)
	if strings.HasSuffix(strings.ToLower(name), ".enc") {
		if cfg.Passphrase == "" {
			return "", nil, fmt.Errorf("remote file is encrypted but no encryption passphrase is saved")
		}
		plain, err := DecryptBackup(data, cfg.Passphrase)
		if err != nil {
			return "", nil, err
		}
		data = plain
		name = strings.TrimSuffix(name, ".enc")
	}
	return name, data, nil
}

func s3ErrorMessage(raw []byte) string {
	var e struct {
		Message string `xml:"Message"`
	}
	if xml.Unmarshal(raw, &e) == nil && e.Message != "" {
		return e.Message
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 240 {
		s = s[:240]
	}
	return s
}

// s3Request signs and performs a GET/DELETE (and simple PUT) request with SigV4.
func s3Request(ctx context.Context, client *http.Client, cfg RemoteConfig, method, canonicalURI, rawQuery string, body []byte) (int, []byte, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	u, err := url.Parse(endpoint)
	if err != nil {
		return 0, nil, err
	}
	payloadHash := sha256.Sum256(body)
	payloadHex := hex.EncodeToString(payloadHash[:])
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}
	host := u.Host
	canonicalHeaders := "host:" + host + "\n" + "x-amz-content-sha256:" + payloadHex + "\n" + "x-amz-date:" + amzDate + "\n"
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := method + "\n" + canonicalURI + "\n" + rawQuery + "\n" + canonicalHeaders + "\n" + signedHeaders + "\n" + payloadHex
	reqHash := sha256.Sum256([]byte(canonicalRequest))
	scope := dateStamp + "/" + region + "/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(reqHash[:])
	kDate := hmacSHA256([]byte("AWS4"+cfg.SecretKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))
	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", cfg.AccessKey, scope, signedHeaders, signature)
	target := endpoint + canonicalURI
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rdr)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Amz-Content-Sha256", payloadHex)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("Authorization", auth)
	req.Header.Set("User-Agent", "LibreCP-backup")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("S3 request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<30))
	return resp.StatusCode, raw, nil
}
