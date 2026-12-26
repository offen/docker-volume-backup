// Copyright 2026 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package s3

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/offen/docker-volume-backup/internal/storage"
)

func TestOptimalPartSize(t *testing.T) {
	const mib = 1024 * 1024
	tests := []struct {
		name         string
		fileSize     int64
		configuredMB int64
		expected     int64
	}{
		{"empty file", 0, 0, 16 * mib},
		{"small file", 1 * mib, 0, 16 * mib},
		{"exactly 10000 default parts", 10000 * 16 * mib, 0, 16 * mib},
		{"one byte over 10000 default parts", 10000*16*mib + 1, 0, 32 * mib},
		{"configured part size", 100 * mib, 5, 5 * mib},
		{"file not larger than configured part size", 5 * mib, 5, 16 * mib},
		{"configured part size too small for file", 100000 * mib, 5, 5 * mib},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := optimalPartSize(test.fileSize, test.configuredMB); got != test.expected {
				t.Errorf("expected %d, got %d", test.expected, got)
			}
		})
	}
}

func TestIsVirtualHostSupported(t *testing.T) {
	tests := []struct {
		endpoint string
		bucket   string
		secure   bool
		expected bool
	}{
		{"s3.amazonaws.com", "backup", true, true},
		{"s3.eu-central-1.amazonaws.com", "backup", true, true},
		{"s3-external-1.amazonaws.com", "backup", true, true},
		{"s3.cn-north-1.amazonaws.com.cn", "backup", true, true},
		{"S3.AMAZONAWS.COM:443", "backup", true, true},
		{"s3.amazonaws.com", "my.backup", true, false},
		{"s3.amazonaws.com", "my.backup", false, true},
		{"storage.googleapis.com", "backup", true, true},
		{"oss-cn-hangzhou.aliyuncs.com", "backup", true, true},
		{"minio:9000", "backup", false, false},
		{"storage.example.com", "backup", true, false},
		{"[::1]:9000", "backup", false, false},
	}
	for _, test := range tests {
		t.Run(test.endpoint+"/"+test.bucket, func(t *testing.T) {
			if got := isVirtualHostSupported(test.endpoint, test.bucket, test.secure); got != test.expected {
				t.Errorf("expected %v, got %v", test.expected, got)
			}
		})
	}
}

// fakeS3 is a minimal S3 API that records the requests it receives.
type fakeS3 struct {
	mu            sync.Mutex
	objects       map[string]time.Time
	location      string
	locationCode  int
	headRegion    string
	putHeaders    []http.Header
	deleteBatches []int
	deleteMD5     []string
	failDelete    string
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(r.URL.Path, "/backup/")
	query := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && query.Has("location"):
		if f.locationCode != 0 {
			w.WriteHeader(f.locationCode)
			_, _ = fmt.Fprint(w, "<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>")
			return
		}
		_, _ = fmt.Fprintf(w, "<LocationConstraint>%s</LocationConstraint>", f.location)
	case r.Method == http.MethodHead:
		w.Header().Set("X-Amz-Bucket-Region", f.headRegion)
		w.WriteHeader(http.StatusMovedPermanently)
	case r.Method == http.MethodPut:
		_, _ = io.Copy(io.Discard, r.Body)
		f.putHeaders = append(f.putHeaders, r.Header.Clone())
		f.objects[key] = time.Now()
		w.Header().Set("ETag", "\"etag\"")
	case r.Method == http.MethodPost && query.Has("uploads"):
		_, _ = fmt.Fprintf(w, "<InitiateMultipartUploadResult><Bucket>backup</Bucket><Key>%s</Key><UploadId>1</UploadId></InitiateMultipartUploadResult>", key)
	case r.Method == http.MethodPost && query.Has("uploadId"):
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = fmt.Fprintf(w, "<CompleteMultipartUploadResult><Bucket>backup</Bucket><Key>%s</Key><ETag>\"etag\"</ETag></CompleteMultipartUploadResult>", key)
	case r.Method == http.MethodGet && query.Get("list-type") == "2":
		f.list(w, query.Get("prefix"), query.Get("continuation-token"))
	case r.Method == http.MethodPost && query.Has("delete"):
		f.delete(w, r)
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

func (f *fakeS3) list(w http.ResponseWriter, prefix, token string) {
	type object struct {
		Key          string
		LastModified string
	}
	type result struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Contents              []object
		IsTruncated           bool
		NextContinuationToken string `xml:",omitempty"`
	}
	var keys []string
	for k := range f.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	start := 0
	if token != "" {
		_, _ = fmt.Sscanf(token, "%d", &start)
	}
	end := min(start+1000, len(keys))
	res := result{IsTruncated: end < len(keys)}
	if res.IsTruncated {
		res.NextContinuationToken = fmt.Sprintf("%d", end)
	}
	for _, k := range keys[start:end] {
		res.Contents = append(res.Contents, object{Key: k, LastModified: f.objects[k].UTC().Format(time.RFC3339)})
	}
	_ = xml.NewEncoder(w).Encode(res)
}

func (f *fakeS3) delete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Objects []struct{ Key string } `xml:"Object"`
	}
	if err := xml.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.deleteBatches = append(f.deleteBatches, len(req.Objects))
	f.deleteMD5 = append(f.deleteMD5, r.Header.Get("Content-Md5"))
	_, _ = fmt.Fprint(w, "<DeleteResult>")
	for _, o := range req.Objects {
		if o.Key == f.failDelete {
			_, _ = fmt.Fprintf(w, "<Error><Key>%s</Key><Code>AccessDenied</Code><Message>Access Denied</Message></Error>", o.Key)
			continue
		}
		delete(f.objects, o.Key)
	}
	_, _ = fmt.Fprint(w, "</DeleteResult>")
}

func newTestBackend(t *testing.T, fake *fakeS3, storageClass string) *s3Storage {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	backend, err := NewStorageBackend(Config{
		Endpoint:        strings.TrimPrefix(server.URL, "http://"),
		EndpointProto:   "http",
		AccessKeyID:     "test",
		SecretAccessKey: "test",
		BucketName:      "backup",
		BucketLookup:    "auto",
		RemotePath:      "sub",
		StorageClass:    storageClass,
	}, func(storage.LogLevel, string, string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	return backend.(*s3Storage)
}

func TestRegionLookup(t *testing.T) {
	tests := []struct {
		name     string
		fake     *fakeS3
		expected string
	}{
		{"location constraint", &fakeS3{location: "eu-central-1"}, "eu-central-1"},
		{"empty location means us-east-1", &fakeS3{location: ""}, "us-east-1"},
		{"legacy EU location", &fakeS3{location: "EU"}, "eu-west-1"},
		{"header fallback", &fakeS3{locationCode: http.StatusForbidden, headRegion: "ap-south-1"}, "ap-south-1"},
		{"default when lookup fails", &fakeS3{locationCode: http.StatusForbidden}, "us-east-1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := newTestBackend(t, test.fake, "")
			if got := b.client.Options().Region; got != test.expected {
				t.Errorf("expected region %s, got %s", test.expected, got)
			}
		})
	}
}

func TestCopy(t *testing.T) {
	fake := &fakeS3{objects: map[string]time.Time{}, location: "us-east-1"}
	b := newTestBackend(t, fake, "STANDARD_IA")

	file := filepath.Join(t.TempDir(), "backup.tar.gz")
	if err := os.WriteFile(file, []byte("backup data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Copy(file); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := fake.objects["sub/backup.tar.gz"]; !ok {
		t.Fatalf("expected object to be uploaded to sub/backup.tar.gz, got %v", fake.objects)
	}
	headers := fake.putHeaders[0]
	if headers.Get("Content-Md5") == "" {
		t.Error("expected a Content-MD5 header on upload")
	}
	if got := headers.Get("X-Amz-Storage-Class"); got != "STANDARD_IA" {
		t.Errorf("expected storage class STANDARD_IA, got %q", got)
	}
	if got := headers.Get("Content-Type"); got != "application/tar+gzip" {
		t.Errorf("expected content type application/tar+gzip, got %q", got)
	}
}

func TestCopyMultipart(t *testing.T) {
	fake := &fakeS3{objects: map[string]time.Time{}, location: "us-east-1"}
	b := newTestBackend(t, fake, "")

	file := filepath.Join(t.TempDir(), "backup.tar.gz")
	if err := os.WriteFile(file, make([]byte, 17*1024*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Copy(file); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.putHeaders) != 2 {
		t.Fatalf("expected 2 parts of at most 16 MiB to be uploaded, got %d", len(fake.putHeaders))
	}
	for _, headers := range fake.putHeaders {
		if headers.Get("Content-Md5") == "" {
			t.Error("expected a Content-MD5 header on every part")
		}
	}
}

func TestCopyMissingFile(t *testing.T) {
	b := newTestBackend(t, &fakeS3{objects: map[string]time.Time{}}, "")
	if err := b.Copy(filepath.Join(t.TempDir(), "missing.tar.gz")); err == nil {
		t.Error("expected an error for a missing file")
	}
}

func TestPrune(t *testing.T) {
	old := time.Now().Add(-14 * 24 * time.Hour)
	fake := &fakeS3{objects: map[string]time.Time{}, location: "us-east-1"}
	for i := range 2500 {
		fake.objects[fmt.Sprintf("sub/backup-%04d.tar.gz", i)] = old
	}
	fake.objects["sub/backup-new.tar.gz"] = time.Now()
	fake.objects["other/backup-0000.tar.gz"] = old
	b := newTestBackend(t, fake, "")

	stats, err := b.Prune(time.Now().Add(-7*24*time.Hour), "backup")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stats.Total != 2501 || stats.Pruned != 2500 {
		t.Errorf("expected 2500 of 2501 to be pruned, got %+v", stats)
	}
	if fmt.Sprint(fake.deleteBatches) != "[1000 1000 500]" {
		t.Errorf("expected delete batches of 1000, got %v", fake.deleteBatches)
	}
	for _, md5 := range fake.deleteMD5 {
		if md5 == "" {
			t.Error("expected a Content-MD5 header on DeleteObjects")
		}
	}
	if len(fake.objects) != 2 {
		t.Errorf("expected 2 objects to remain, got %d", len(fake.objects))
	}
}

func TestPruneDeleteErrors(t *testing.T) {
	old := time.Now().Add(-14 * 24 * time.Hour)
	fake := &fakeS3{
		objects:    map[string]time.Time{"sub/a.tar.gz": old, "sub/b.tar.gz": old, "sub/c.tar.gz": time.Now()},
		location:   "us-east-1",
		failDelete: "sub/b.tar.gz",
	}
	b := newTestBackend(t, fake, "")

	_, err := b.Prune(time.Now().Add(-7*24*time.Hour), "")
	if err == nil || !strings.Contains(err.Error(), "sub/b.tar.gz") || !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("expected an error naming the object that failed, got %v", err)
	}
}
