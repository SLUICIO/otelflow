package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/sluicio/otelflow/internal/registry"
)

// An app embedding OTelFlow reads features from /api/meta to tell an
// OTelFlow with the #edit= embed from an older one.
func TestMetaFeatures(t *testing.T) {
	reg, err := registry.Load()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	NewServer(reg).Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/meta", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/meta: %d", rec.Code)
	}
	var meta struct {
		Versions []string `json:"versions"`
		Features []string `json:"features"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.Versions) == 0 {
		t.Error("versions missing")
	}
	if !slices.Contains(meta.Features, "edit") {
		t.Errorf(`features %v lack "edit"`, meta.Features)
	}
}
