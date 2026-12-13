package plugin_logrotate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"m7s.live/v5/plugin/logrotate/pb"
)

type trackingLogRotate struct {
	*LogRotatePlugin
	fileName string
}

func (h *trackingLogRotate) Get(ctx context.Context, req *pb.RequestFileInfo) (*pb.ResponseOpen, error) {
	h.fileName = req.FileName
	return h.LogRotatePlugin.Get(ctx, req)
}

func TestGetConfinesFilesToLogDirectory(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(filepath.Join(logs, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(logs, "current.log"):       "current log",
		filepath.Join(logs, "nested", "old.log"): "old log",
		filepath.Join(dir, "secret.txt"):         "outside secret",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h := &LogRotatePlugin{Path: logs}
	for _, tc := range []struct {
		name string
		want string
	}{
		{"current.log", "current log"},
		{"nested/old.log", "old log"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := h.Get(context.Background(), &pb.RequestFileInfo{FileName: tc.name})
			if err != nil || got.GetData() != tc.want {
				t.Fatalf("Get(%q) = %v, %v; want %q", tc.name, got, err, tc.want)
			}
		})
	}
	for _, name := range []string{"../secret.txt", "nested/../../secret.txt", filepath.Join(dir, "secret.txt"), "missing.log"} {
		t.Run(name, func(t *testing.T) {
			if got, err := h.Get(context.Background(), &pb.RequestFileInfo{FileName: name}); err == nil {
				t.Fatalf("Get(%q) = %v, want error", name, got)
			}
		})
	}

	if err := os.Symlink(filepath.Join(dir, "secret.txt"), filepath.Join(logs, "escape.log")); err != nil {
		t.Logf("symlink test skipped: %v", err)
	} else if got, err := h.Get(context.Background(), &pb.RequestFileInfo{FileName: "escape.log"}); err == nil {
		t.Fatalf("Get through escaping symlink = %v, want error", got)
	}

	mux := runtime.NewServeMux()
	tracking := &trackingLogRotate{LogRotatePlugin: h}
	if err := pb.RegisterApiHandlerServer(context.Background(), mux, tracking); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path     string
		fileName string
		ok       bool
	}{
		{"/logrotate/api/get/current.log", "current.log", true},
		{"/logrotate/api/get/%2e%2e%2fsecret.txt", "../secret.txt", false},
		{"/logrotate/api/get/nested/%2e%2e%2f%2e%2e%2fsecret.txt", "nested/../../secret.txt", false},
		{"/logrotate/api/get/escape.log", "escape.log", false},
	} {
		t.Run("HTTP "+tc.path, func(t *testing.T) {
			tracking.fileName = ""
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if tracking.fileName != tc.fileName {
				t.Fatalf("gateway passed %q, want %q", tracking.fileName, tc.fileName)
			}
			if tc.ok {
				if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "current log") {
					t.Fatalf("status %d, body %q", w.Code, w.Body.String())
				}
			} else if w.Code == http.StatusOK || strings.Contains(w.Body.String(), "outside secret") {
				t.Fatalf("unexpected access: status %d, body %q", w.Code, w.Body.String())
			}
		})
	}
}
