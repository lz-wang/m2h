package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func issue(t *testing.T, f *annotationFixture, permission string, resource map[string]any, want int) string {
	t.Helper()
	status, tok := (&tokenFixture{f.authedTestServer}).createTokenViaSession(t, f.alice, map[string]any{"kind": "persistent", "name": "agent", "scope": map[string]any{"permission": permission, "resource": resource}})
	if status != want {
		t.Fatalf("create %q = %d", permission, status)
	}
	return tok.Secret
}

func callAgent(t *testing.T, f *annotationFixture, token, method, path string, payload any, want int) []byte {
	t.Helper()
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(method, f.server.URL+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	res := f.do(req)
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, res.StatusCode, want, data)
	}
	return data
}

func TestFeedbackWorkflow(t *testing.T) {
	f := newAnnotationFixture(t)
	all := map[string]any{"type": "all_published"}
	issue(t, f, "write", all, 403)
	f.stack.writers = []string{"alice"}
	issue(t, f, "document:read", all, 400)
	issue(t, f, "search:read", all, 400)
	read := issue(t, f, "read", all, 201)
	write := issue(t, f, "write", all, 201)
	grant := map[string]any{"type": "document", "rootId": f.document.Ref.RootID, "path": "guide.md"}
	one := issue(t, f, "read", grant, 201)
	response := f.createAnnotation(t, f.bob, "Please review")
	response.Body.Close()
	if response.StatusCode != 201 {
		t.Fatal(response.StatusCode)
	}
	for _, p := range []string{"/api/annotations?path=guide.md", "/api/feedback?path=guide.md", "/api/search?q=Guide", "/api/files", "/api/capabilities", "/api/refs", "/assets/asset.txt"} {
		callAgent(t, f, read, "GET", p, nil, 200)
	}
	callAgent(t, f, one, "GET", "/api/refs", nil, 403)
	callAgent(t, f, one, "GET", "/assets/asset.txt", nil, 403)
	writeTestFile(t, filepath.Join(f.docsDir, "guide.md"), "# Guide\n\n[file](asset.txt)\n")
	callAgent(t, f, one, "GET", "/assets/asset.txt", nil, 200)
	callAgent(t, f, one, "GET", "/api/tokens", nil, 403)
	callAgent(t, f, write, "PATCH", "/api/feedback", nil, 405)
	callAgent(t, f, read, "GET", "/api/feedback?path=other.md", nil, 200)
	callAgent(t, f, read, "GET", "/api/feedback?status=foo", nil, 400)
	callAgent(t, f, read, "GET", "/api/feedback?bad=x", nil, 400)
	callAgent(t, f, read, "GET", "/api/refs?bad=x", nil, 400)
	callAgent(t, f, read, "GET", "/api/feedback/missing", nil, 404)
	data := callAgent(t, f, one, "GET", "/api/feedback?status=open", nil, 200)
	var result struct{ Annotations []feedbackItem }
	if err := json.Unmarshal(data, &result); err != nil || len(result.Annotations) != 1 {
		t.Fatalf("%v %s", err, data)
	}
	a := result.Annotations[0]
	url := "/api/feedback/" + a.ID
	callAgent(t, f, read, "PATCH", url, nil, 403)
	callAgent(t, f, write, "PATCH", url, map[string]string{"status": "wrong"}, 400)
	callAgent(t, f, write, "PATCH", url, map[string]string{"status": "resolved"}, 409)
	req := map[string]any{"status": "resolved", "updatedAt": a.UpdatedAt}
	restricted := func(action string) string {
		status, tok := (&tokenFixture{f.authedTestServer}).createTokenViaSession(t, f.alice, map[string]any{"kind": "persistent", "name": "limited", "scope": map[string]any{"permission": "write", "resource": all, "actions": []string{action}}})
		if status != 201 {
			t.Fatal(status)
		}
		return tok.Secret
	}
	callAgent(t, f, restricted("update"), "PATCH", url, req, 403)
	callAgent(t, f, restricted("feedback"), "PATCH", url, req, 200)
	callAgent(t, f, write, "PATCH", url, req, 200)
	data = callAgent(t, f, read, "GET", url, nil, 200)
	if json.Unmarshal(data, &a) != nil || a.Status != "resolved" || a.Comment != "Please review" {
		t.Fatal(string(data))
	}
	req["updatedAt"] = a.UpdatedAt
	req["status"] = "open"
	callAgent(t, f, write, "PATCH", url, req, 200)
	data = callAgent(t, f, read, "GET", "/api/feedback?status=resolved", nil, 200)
	if strings.Contains(string(data), a.ID) {
		t.Fatal(fmt.Sprint(data))
	}
	f.stack.writers = nil
	callAgent(t, f, write, "GET", "/api/capabilities", nil, 403)
}
