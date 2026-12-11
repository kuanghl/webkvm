package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestLimitRequestBodyCapsJSONHandlers reproduces a measured DoS.
//
// Handlers all over the API call json.NewDecoder(r.Body).Decode(&req)
// with no bound, and there was no global cap. Verified against the live
// backend: a single 200 MB POST to /api/nodes — answered 400
// "uri is required", so it never reached any business logic — pushed
// the process RSS from 100 MB to 754 MB. Go returns that memory to the
// OS only lazily, so a few concurrent requests from any authenticated
// user are enough to OOM the backend, killing every VM console and the
// UI along with it.
func TestLimitRequestBodyCapsJSONHandlers(t *testing.T) {
	var decoded struct {
		Name string `json:"name"`
	}
	var decodeErr error
	h := limitRequestBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decodeErr = json.NewDecoder(r.Body).Decode(&decoded)
		w.WriteHeader(http.StatusOK)
	}))

	body := `{"name":"` + strings.Repeat("A", int(defaultMaxBodyBytes)+4096) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/nodes", strings.NewReader(body))
	h.ServeHTTP(httptest.NewRecorder(), req)

	if decodeErr == nil {
		t.Fatalf("an oversized body must fail to decode; handler read %d bytes", len(decoded.Name))
	}
	if !strings.Contains(decodeErr.Error(), "too large") {
		t.Errorf("expected a MaxBytesReader error, got: %v", decodeErr)
	}
}

// TestLimitRequestBodyAllowsNormalPayloads: the cap must be invisible
// to real traffic. A few KB of JSON is the normal shape of every
// mutation in the API.
func TestLimitRequestBodyAllowsNormalPayloads(t *testing.T) {
	var decoded struct {
		Name string `json:"name"`
	}
	var decodeErr error
	h := limitRequestBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decodeErr = json.NewDecoder(r.Body).Decode(&decoded)
	}))

	body := `{"name":"` + strings.Repeat("A", 8192) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/nodes", strings.NewReader(body))
	h.ServeHTTP(httptest.NewRecorder(), req)

	if decodeErr != nil {
		t.Fatalf("an 8 KB payload must be accepted, got: %v", decodeErr)
	}
	if len(decoded.Name) != 8192 {
		t.Errorf("payload was truncated: got %d bytes", len(decoded.Name))
	}
}

func TestLimitRequestBodyUploadRoutes(t *testing.T) {
	size := defaultMaxBodyBytes + 1
	for _, tc := range []struct {
		method string
		path   string
		upload bool
	}{
		{http.MethodPost, "/api/storage/upload-iso", true},
		{http.MethodPost, "/api/storage/upload-iso/raw?name=test.iso", true},
		{http.MethodPost, "/api/storage/upload-disk", true},
		{http.MethodPost, "/api/media/upload", true},
		{http.MethodPost, "/api/vms/import", true},
		{http.MethodPost, "/api/vms/import-ova", true},
		{http.MethodPost, "/api/vms/abc-123/cover", true},
		{http.MethodPatch, "/api/vms/import", false},
		{http.MethodPatch, "/api/vms/import-ova", false},
		{http.MethodPatch, "/api/vms/import-test", false},
		{http.MethodPost, "/api/vms/import-test/disks", false},
		{http.MethodPost, "/api/vms/%69mport", false},
		{http.MethodPost, "/api/storage/upload-iso/raw/extra", false},
		{http.MethodPost, "/api/media/upload-extra", false},
		{http.MethodDelete, "/api/vms/abc-123/cover", false},
		{http.MethodPost, "/api/vms//cover", false},
		{http.MethodPost, "/api/vms/cover", false},
		{http.MethodPost, "/api/vms/a/b/cover", false},
		{http.MethodPost, "/api/vms/abc-123/cover/x", false},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			var read int64
			var readErr error
			h := limitRequestBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				read, readErr = io.Copy(io.Discard, r.Body)
			}))
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(strings.Repeat("x", int(size))))
			h.ServeHTTP(httptest.NewRecorder(), req)
			if tc.upload {
				if read != size || readErr != nil {
					t.Fatalf("upload read %d of %d bytes: %v", read, size, readErr)
				}
				return
			}
			var tooLarge *http.MaxBytesError
			if read != defaultMaxBodyBytes || !errors.As(readErr, &tooLarge) {
				t.Fatalf("read %d bytes, err = %v; want a body limit error at %d bytes", read, readErr, defaultMaxBodyBytes)
			}
		})
	}
}

// The transfers route is exempt from the global cap for its multipart
// branch, which left its JSON branch (action=download / action=copy)
// unbounded: a 2 GB JSON body was buffered straight into memory by the
// decoder. MachineTransferStart now installs its own 1 MiB limit there.
func TestDecodeJSONLimitedBoundsTheExemptJSONBranch(t *testing.T) {
	var out struct {
		RemotePath string `json:"remote_path"`
	}
	req := httptest.NewRequest(http.MethodPost, "/api/ssh-machines/m-1/transfers",
		strings.NewReader(`{"remote_path":"`+strings.Repeat("A", 2<<20)+`"}`))
	rec := httptest.NewRecorder()
	err := decodeJSONLimited(rec, req, &out, 1<<20)
	var tooBig *http.MaxBytesError
	if !errors.As(err, &tooBig) {
		t.Fatalf("err = %v, want a MaxBytesError", err)
	}

	small := httptest.NewRequest(http.MethodPost, "/api/ssh-machines/m-1/transfers",
		strings.NewReader(`{"remote_path":"/var/log","action":"copy"}`))
	if err := decodeJSONLimited(httptest.NewRecorder(), small, &out, 1<<20); err != nil {
		t.Fatalf("a normal copy request must decode, got %v", err)
	}
	if out.RemotePath != "/var/log" {
		t.Fatalf("decoded = %+v", out)
	}
}

// A path that is exempt must still be readable in full, and one that is
// not must be capped: the exemption list is the whole defence here.
func TestExemptFromGlobalLimitKeepsOtherRoutesCapped(t *testing.T) {
	read := 0
	h := limitRequestBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			read += n
			if err != nil {
				return
			}
		}
	}))
	size := int(defaultMaxBodyBytes) * 2
	// Same machine id, different suffix: /sftp/mkdir is a small JSON
	// route and must not inherit the upload exemption.
	req := httptest.NewRequest(http.MethodPost, "/api/ssh-machines/m-1/sftp/mkdir",
		strings.NewReader(strings.Repeat("x", size)))
	h.ServeHTTP(httptest.NewRecorder(), req)
	if read > int(defaultMaxBodyBytes) {
		t.Fatalf("a JSON route read %d bytes; the global cap must apply", read)
	}
}

// SFTP upload transfers land on /api/ssh-machines/{id}/transfers: an id
// segment in the middle, so no prefix match, and a multipart body the
// handler bounds itself at 4 GiB. Under the global 1 MiB cap every file
// over that was truncated into a 400 before the handler ever ran.
func TestExemptFromGlobalLimitTransferRoute(t *testing.T) {
	cases := map[string]bool{
		"/api/ssh-machines/m-1/transfers":          true,
		"/api/ssh-machines/host/transfers":         true,
		"/api/ssh-machines//transfers":             false, // empty id segment
		"/api/ssh-machines/transfers":              false, // no id segment
		"/api/ssh-machines/a/b/transfers":          false, // deeper than one segment
		"/api/ssh-machines/m-1/transfers/x/result": false, // the download-result GET
		"/api/ssh-machines/m-1":                    false,
		"/api/ssh-machines/m-1/sftp/mkdir":         false,
		"/api/ssh-machines/m-1/terminal/ticket":    false,
	}
	for path, want := range cases {
		if got := exemptUploadPath(path); got != want {
			t.Errorf("exemptUploadPath(%q) = %v, want %v", path, got, want)
		}
	}

	var handlerSaw int64
	h := limitRequestBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		handlerSaw = n
	}))
	size := int64(defaultMaxBodyBytes) * 3
	req := httptest.NewRequest(http.MethodPost, "/api/ssh-machines/m-1/transfers",
		strings.NewReader(strings.Repeat("x", int(size))))
	h.ServeHTTP(httptest.NewRecorder(), req)
	if handlerSaw != size {
		t.Fatalf("transfer upload was capped by the global limit: read %d of %d", handlerSaw, size)
	}
}
