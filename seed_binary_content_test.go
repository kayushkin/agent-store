package agentstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// notUTF8 holds bytes encoding/json cannot carry in a string (0x8b, 0xff and
// 0xc3 0x28 are not legal UTF-8), so they become U+FFFD there.
const notUTF8 = "\x1f\x8b\x08\x00\xff\xc3\x28\x00ok"

func trackedNonUTF8File(t *testing.T) (*Store, *http.ServeMux, TrackedFile) {
	t.Helper()
	scanFixture(t, map[string]string{"CLAUDE.md": notUTF8})
	s, mux := NewTestServer(t)
	if _, err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	return s, mux, onlyTrackedFile(t, s)
}

func TestVersionContentCarriesBytesThatAreNotUTF8AsBase64(t *testing.T) {
	s, mux, _ := trackedNonUTF8File(t)
	e, _ := manifestEntryFor(t, s, "m1")

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/versions/%d/content", e.VersionID), nil))
	if w.Code != 200 {
		t.Fatalf("GET content -> %d %s", w.Code, w.Body.String())
	}
	var payload struct {
		Content       string `json:"content"`
		ContentBase64 string `json:"content_base64"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload.ContentBase64)
	if err != nil {
		t.Fatalf("content_base64 %q: %v", payload.ContentBase64, err)
	}
	if string(decoded) != notUTF8 {
		t.Errorf("content_base64 decodes to %x, want %x", decoded, notUTF8)
	}
	sum := sha256.Sum256(decoded)
	if hex.EncodeToString(sum[:]) != e.SHA256 {
		t.Errorf("decoded bytes do not hash to the manifest's sha %s", e.SHA256)
	}
	if payload.Content == notUTF8 {
		t.Errorf("the JSON string field kept non-UTF-8 bytes intact; this test's premise is wrong")
	}
}

func TestDriftSentAsBase64IsStoredByteForByte(t *testing.T) {
	s, mux, f := trackedNonUTF8File(t)
	drift := "\xfe\xfflocal edit"
	body, _ := json.Marshal(map[string]any{
		"machine_id":      "m1",
		"tracked_file_id": f.ID,
		"content":         drift,
		"content_base64":  base64.StdEncoding.EncodeToString([]byte(drift)),
	})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/seed/drift", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("POST /seed/drift -> %d %s", w.Code, w.Body.String())
	}
	var v TrackedFileVersion
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	stored, err := s.ReadVersionContent(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(stored) != drift {
		t.Errorf("stored drift is %x, want %x", stored, drift)
	}
}

func TestDriftFromARunnerThatSendsOnlyTheStringIsStillKept(t *testing.T) {
	s, mux, f := trackedNonUTF8File(t)
	body, _ := json.Marshal(map[string]any{
		"machine_id":      "m1",
		"tracked_file_id": f.ID,
		"content":         "edited on the runner\n",
	})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/seed/drift", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("POST /seed/drift -> %d %s", w.Code, w.Body.String())
	}
	var v TrackedFileVersion
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	stored, err := s.ReadVersionContent(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(stored) != "edited on the runner\n" {
		t.Errorf("stored drift is %q", stored)
	}
}

func TestDriftWithContentBase64ThatIsNotBase64IsA400(t *testing.T) {
	_, mux, f := trackedNonUTF8File(t)
	body, _ := json.Marshal(map[string]any{
		"machine_id":      "m1",
		"tracked_file_id": f.ID,
		"content":         "x",
		"content_base64":  "not base64!",
	})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/seed/drift", bytes.NewReader(body)))
	if w.Code != 400 {
		t.Fatalf("POST /seed/drift with bad base64 -> %d %s, want 400", w.Code, w.Body.String())
	}
}
