package connector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestConfluenceConnectorSyncPagesCommentsAndAttachments(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{
		"index_mode":        "page",
		"page_id":           "123",
		"index_recursively": true,
		"batch_size":        10,
	})
	session, err := connector.OpenSync(context.Background(), SyncRequest{
		FromBeginning: true,
		WindowEnd:     confluenceTestTime(t, "2026-01-03T00:00:00Z"),
	})
	if err != nil {
		t.Fatalf("OpenSync() error = %v", err)
	}
	defer func() { _ = session.Close() }()

	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch() error = %v", err)
	}
	if len(batch.Documents) != 2 {
		t.Fatalf("len(documents) = %d, want 2", len(batch.Documents))
	}

	page := batch.Documents[0]
	if page.SourceID != server.URL+"/wiki/display/SPACE/Page" {
		t.Fatalf("page SourceID = %q", page.SourceID)
	}
	if page.SemanticIdentifier != "Engineering / Root / Page" {
		t.Fatalf("page SemanticIdentifier = %q", page.SemanticIdentifier)
	}
	if !strings.Contains(string(page.Blob), "Hello Confluence") || !strings.Contains(string(page.Blob), "Comment text") {
		t.Fatalf("page blob did not include page and comment text: %q", string(page.Blob))
	}
	if page.Extension != ".txt" {
		t.Fatalf("page Extension = %q", page.Extension)
	}
	if page.Metadata["space"] != "Engineering" {
		t.Fatalf("page metadata = %#v", page.Metadata)
	}
	if page.Fingerprint != contentFingerprint(page.Blob) {
		t.Fatalf("page fingerprint mismatch")
	}

	attachment := batch.Documents[1]
	if attachment.SourceID != server.URL+"/wiki/download/attachments/file.txt?version=1" {
		t.Fatalf("attachment SourceID = %q", attachment.SourceID)
	}
	if attachment.Extension != ".txt" {
		t.Fatalf("attachment Extension = %q", attachment.Extension)
	}
	if attachment.SemanticIdentifier != "Engineering / Root / Page / file.txt" {
		t.Fatalf("attachment SemanticIdentifier = %q", attachment.SemanticIdentifier)
	}
	if string(attachment.Blob) != "attachment bytes" {
		t.Fatalf("attachment Blob = %q", string(attachment.Blob))
	}
	if attachment.Metadata["parent_page_id"] != page.SourceID {
		t.Fatalf("attachment metadata = %#v", attachment.Metadata)
	}
	if batch.Checkpoint == nil || batch.Checkpoint.SourceID != attachment.SourceID {
		t.Fatalf("checkpoint = %#v", batch.Checkpoint)
	}

	_, err = session.NextBatch(context.Background())
	if !errors.Is(err, io.EOF) {
		t.Fatalf("second NextBatch() error = %v, want EOF", err)
	}
}

func TestConfluenceConnectorResume(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 1})
	session, err := connector.OpenSync(context.Background(), SyncRequest{
		FromBeginning: true,
		WindowEnd:     confluenceTestTime(t, "2026-01-03T00:00:00Z"),
	})
	if err != nil {
		t.Fatalf("OpenSync() error = %v", err)
	}
	first, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("first NextBatch() error = %v", err)
	}

	resumed, err := connector.OpenSync(context.Background(), SyncRequest{
		FromBeginning: true,
		WindowEnd:     confluenceTestTime(t, "2026-01-03T00:00:00Z"),
		Resume:        first.Checkpoint,
	})
	if err != nil {
		t.Fatalf("resumed OpenSync() error = %v", err)
	}
	batch, err := resumed.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("resumed NextBatch() error = %v", err)
	}
	if len(batch.Documents) != 1 || batch.Documents[0].Extension != ".txt" || batch.Documents[0].SourceID == first.Documents[0].SourceID {
		t.Fatalf("resumed batch = %#v first = %#v", batch.Documents, first.Documents)
	}
}

func TestConfluenceConnectorOpenSyncResumeRejectsMissingCheckpoint(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"batch_size": 1})
	session, err := connector.OpenSync(context.Background(), SyncRequest{
		FromBeginning: true,
		WindowEnd:     confluenceTestTime(t, "2026-01-03T00:00:00Z"),
		Resume:        &SyncCheckpoint{},
	})
	if session != nil || err == nil || !errors.Is(err, ErrSyncResumeInvalid) {
		t.Fatalf("resume OpenSync = session %v, err %v, want ErrSyncResumeInvalid", session, err)
	}
}

func TestConfluenceConnectorPrune(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, nil)
	session, err := connector.OpenPrune(context.Background(), PruneRequest{})
	if err != nil {
		t.Fatalf("OpenPrune() error = %v", err)
	}
	defer func() { _ = session.Close() }()

	batch, err := session.NextBatch(context.Background())
	if err != nil {
		t.Fatalf("NextBatch() error = %v", err)
	}
	got := map[string]bool{}
	for _, doc := range batch.Documents {
		got[doc.SourceID] = true
	}
	for _, want := range []string{
		server.URL + "/wiki/display/SPACE/Page",
		server.URL + "/wiki/download/attachments/file.txt?version=1",
	} {
		if !got[want] {
			t.Fatalf("missing prune source id %q in %#v", want, batch.Documents)
		}
	}
}

func TestConfluenceConnectorValidateMapsUnauthorized(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusUnauthorized)
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, nil)
	err := connector.ValidateConnectorSetting(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "invalid or expired") {
		t.Fatalf("ValidateConnectorSetting() error = %v", err)
	}
}

func TestConfluenceConnectorValidateCloudUsesV2API(t *testing.T) {
	server := newConfluenceFixtureServer(t, http.StatusOK)
	defer server.Close()

	cases := []struct {
		name      string
		overrides map[string]any
		wantErr   string
	}{
		{name: "everything", overrides: map[string]any{"index_mode": "everything"}},
		{name: "space", overrides: map[string]any{"index_mode": "space", "space": "SPACE"}},
		{name: "unknown space", overrides: map[string]any{"index_mode": "space", "space": "NOPE"}, wantErr: `space "NOPE" not found`},
		{name: "page", overrides: map[string]any{"index_mode": "page", "page_id": "123", "index_recursively": true}},
		{name: "unknown page", overrides: map[string]any{"index_mode": "page", "page_id": "999"}, wantErr: `no page or folder with ID "999"`},
		{name: "folder recursive", overrides: map[string]any{"index_mode": "page", "page_id": "777", "index_recursively": true}},
		{name: "folder not recursive", overrides: map[string]any{"index_mode": "page", "page_id": "777"}, wantErr: "turn on index recursively"},
		{name: "empty folder", overrides: map[string]any{"index_mode": "page", "page_id": "778", "index_recursively": true}, wantErr: `no Confluence pages found in folder "778"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			connector := newTestConfluenceConnector(t, server.URL, tc.overrides)
			err := connector.ValidateConnectorSetting(context.Background(), nil)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("ValidateConnectorSetting() error = %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("ValidateConnectorSetting() error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestConfluenceConnectorValidateDataCenterUsesV1API(t *testing.T) {
	withConnectorLoopbackTestHook(t)
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/rest/api/space":
			writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{{"key": "SPACE", "name": "Engineering"}}})
		case "/rest/api/space/SPACE":
			writeConfluenceJSON(t, w, map[string]any{"key": "SPACE", "name": "Engineering"})
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	defer server.Close()

	connector := newTestConfluenceConnector(t, server.URL, map[string]any{"is_cloud": false, "index_mode": "space", "space": "SPACE"})
	if err := connector.ValidateConnectorSetting(context.Background(), nil); err != nil {
		t.Fatalf("ValidateConnectorSetting() error = %v", err)
	}
	if strings.Join(paths, ",") != "/rest/api/space,/rest/api/space/SPACE" {
		t.Fatalf("requested paths = %v", paths)
	}
}

func newTestConfluenceConnector(t *testing.T, wikiBase string, overrides map[string]any) *ConfluenceConnector {
	t.Helper()
	config := map[string]any{
		"wiki_base":  wikiBase,
		"is_cloud":   true,
		"batch_size": 10,
		"credentials": map[string]any{
			"confluence_username":     "user@example.com",
			"confluence_access_token": "token",
		},
	}
	for key, value := range overrides {
		config[key] = value
	}
	connector, err := NewConfluenceConnector(config)
	if err != nil {
		t.Fatalf("NewConfluenceConnector() error = %v", err)
	}
	return connector
}

func newConfluenceFixtureServer(t *testing.T, validateStatus int) *httptest.Server {
	t.Helper()
	withConnectorLoopbackTestHook(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if validateStatus != http.StatusOK && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/") {
			http.Error(w, "unauthorized", validateStatus)
			return
		}
		if !confluenceHasBasicAuth(r, "user@example.com", "token") {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/wiki/rest/api/space"):
			// Confluence Cloud removed the v1 space endpoints.
			http.Error(w, `{"statusCode":410,"message":"Gone"}`, http.StatusGone)
		case r.URL.Path == "/wiki/api/v2/spaces":
			if keys := r.URL.Query().Get("keys"); keys != "" && keys != "SPACE" {
				writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{}})
				return
			}
			writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{{"id": "98305", "key": "SPACE", "name": "Engineering"}}})
		case r.URL.Path == "/wiki/api/v2/pages/123":
			writeConfluenceJSON(t, w, map[string]any{"id": "123", "title": "Page"})
		case strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/"):
			http.Error(w, `{"errors":[{"status":404,"title":"Not Found"}]}`, http.StatusNotFound)
		case r.URL.Path == "/wiki/api/v2/folders/777" || r.URL.Path == "/wiki/api/v2/folders/778":
			writeConfluenceJSON(t, w, map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/folders/"), "type": "folder"})
		case strings.HasPrefix(r.URL.Path, "/wiki/api/v2/folders/"):
			http.Error(w, `{"errors":[{"status":404,"title":"Not Found"}]}`, http.StatusNotFound)
		case r.URL.Path == "/wiki/rest/api/content/search":
			cql := r.URL.Query().Get("cql")
			switch {
			case strings.Contains(cql, "type=page") && strings.Contains(cql, "ancestor='778'"):
				writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{}})
			case strings.Contains(cql, "type=page"):
				writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{confluenceFixturePage()}})
			case strings.Contains(cql, "type=comment"):
				writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{confluenceFixtureComment()}})
			case strings.Contains(cql, "type=attachment"):
				writeConfluenceJSON(t, w, map[string]any{"results": []map[string]any{confluenceFixtureAttachment()}})
			default:
				t.Errorf("Unexpected CQL: %q", cql)
				http.Error(w, "unexpected cql", http.StatusInternalServerError)
			}
		case r.URL.Path == "/wiki/download/attachments/file.txt":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("attachment bytes"))
		default:
			t.Errorf("unexpected request %s", r.URL.String())
			http.Error(w, "unexpected request", http.StatusInternalServerError)
		}
	}))
	return server
}

func confluenceHasBasicAuth(r *http.Request, username, password string) bool {
	const prefix = "Basic "
	raw := r.Header.Get("Authorization")
	if !strings.HasPrefix(raw, prefix) {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(raw, prefix))
	if err != nil {
		return false
	}
	return string(decoded) == username+":"+password
}

func writeConfluenceJSON(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Errorf("encode fixture: %v", err)
	}
}

func confluenceFixturePage() map[string]any {
	return map[string]any{
		"id":    123,
		"type":  "page",
		"title": "Page",
		"body":  map[string]any{"storage": map[string]any{"value": "<p>Hello <strong>Confluence</strong></p>"}},
		"space": map[string]any{"key": "SPACE", "name": "Engineering"},
		"ancestors": []map[string]any{
			{"title": "Root"},
		},
		"version":  map[string]any{"when": "2026-01-01T10:00:00Z"},
		"metadata": map[string]any{"labels": map[string]any{"results": []map[string]any{{"name": "docs"}}}},
		"_links":   map[string]any{"webui": "/display/SPACE/Page"},
	}
}

func confluenceFixtureComment() map[string]any {
	return map[string]any{
		"id":      456,
		"type":    "comment",
		"title":   "Comment",
		"body":    map[string]any{"storage": map[string]any{"value": "<p>Comment text</p>"}},
		"version": map[string]any{"when": "2026-01-01T11:00:00Z"},
		"_links":  map[string]any{"webui": "/display/SPACE/Page?focusedCommentId=c1"},
	}
}

func confluenceFixtureAttachment() map[string]any {
	return map[string]any{
		"id":    789,
		"type":  "attachment",
		"title": "file.txt",
		"space": map[string]any{"key": "SPACE", "name": "Engineering"},
		"metadata": map[string]any{
			"mediaType": "text/plain",
			"labels":    map[string]any{"results": []map[string]any{{"name": "file"}}},
		},
		"extensions": map[string]any{"fileSize": 16},
		"version":    map[string]any{"when": "2026-01-01T12:00:00Z"},
		"_links": map[string]any{
			"webui":    "/download/attachments/file.txt?version=1",
			"download": "/download/attachments/file.txt?version=1",
		},
	}
}

func confluenceTestTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse test time %q: %v", value, err)
	}
	return parsed
}

func TestBuildConfluenceDocumentIDAddsWikiForCloud(t *testing.T) {
	got := buildConfluenceDocumentID("https://example.atlassian.net", "/display/SPACE/Page", true)
	want := "https://example.atlassian.net/wiki/display/SPACE/Page"
	if got != want {
		t.Fatalf("buildConfluenceDocumentID() = %q, want %q", got, want)
	}

	got = buildConfluenceDocumentID("https://example.atlassian.net/wiki", "/display/SPACE/Page", true)
	if got != want {
		t.Fatalf("buildConfluenceDocumentID() with wiki base = %q, want %q", got, want)
	}
}

func TestConfluenceCQLPathEscapesQuery(t *testing.T) {
	raw := confluenceCQLPath("type=page and space='A B'", "version", 10)
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse path: %v", err)
	}
	if parsed.Query().Get("cql") != "type=page and space='A B'" {
		t.Fatalf("cql = %q", parsed.Query().Get("cql"))
	}
}

func TestConfluenceCQLQuoteEscapesBackslashes(t *testing.T) {
	got := confluenceCQLQuote(`path\name's`)
	want := `path\\name\'s`
	if got != want {
		t.Fatalf("confluenceCQLQuote() = %q, want %q", got, want)
	}
}

// TestConfluenceCQLUpperBoundCoversWholeMinute pins the exclusive upper bound for
// pages and attachments. CQL cannot express the seconds of the window end, so an
// inclusive `<=` on the truncated value drops the rest of that minute and the
// next window's lower bound skips those pages and attachments forever.
func TestConfluenceCQLUpperBoundCoversWholeMinute(t *testing.T) {
	connector := newTestConfluenceConnector(t, "https://example.atlassian.net/wiki", map[string]any{
		"index_mode": "page",
		"page_id":    "123",
	})
	end := mustTime(t, "2026-01-04T00:00:30Z")

	cases := map[string]string{
		"page":       connector.pageCQL(nil, end, false),
		"attachment": connector.attachmentCQL("123", nil, end, false),
	}
	for name, cql := range cases {
		if !strings.Contains(cql, `lastmodified < '2026-01-04 00:01'`) {
			t.Fatalf("%s CQL = %q, want an exclusive bound at the next minute tick", name, cql)
		}
		if strings.Contains(cql, `lastmodified <=`) {
			t.Fatalf("%s CQL = %q, want no inclusive upper bound", name, cql)
		}
	}
}

func TestConfluenceSemanticIdentifierAlwaysUsesFullPath(t *testing.T) {
	// Every identifier carries the full hierarchical path: space, ancestors, title.
	got := confluenceSemanticIdentifier("Engineering", []string{"Root"}, "Page")
	if got != "Engineering / Root / Page" {
		t.Fatalf("first occurrence identifier = %q, want full path", got)
	}
	if again := confluenceSemanticIdentifier("Engineering", []string{"Root"}, "Page"); again != got {
		t.Fatalf("later occurrence identifier = %q, want stable %q", again, got)
	}
	if bare := confluenceSemanticIdentifier("", nil, "Standalone"); bare != "Standalone" {
		t.Fatalf("no-space identifier = %q, want title only", bare)
	}
	if unnamed := confluenceSemanticIdentifier("Space", nil, ""); unnamed != "Space / Untitled" {
		t.Fatalf("untitled identifier = %q, want Space / Untitled", unnamed)
	}
}

func TestConfluenceWindowKeepsWhatTheCQLAlreadyReturned(t *testing.T) {
	// CQL accepts minute precision only, so pageCQL asks for everything from the
	// start of the waterline minute. The previous run's upper bound is the same
	// minute, so a page updated just before the waterline is covered by neither
	// run unless filtering accepts the same lower bound the query sent.
	start := mustTime(t, "2026-10-27T10:05:30Z")
	end := mustTime(t, "2026-10-27T10:06:00Z")
	if got := confluenceCQLTime(start); got != "2026-10-27 10:05" {
		t.Fatalf("confluenceCQLTime(%v) = %q, want minute precision", start, got)
	}
	inside := mustTime(t, "2026-10-27T10:05:10Z")
	if !inConfluenceWindow(inside, &start, end) {
		t.Fatalf("page updated at %v was dropped although the CQL lower bound covers it", inside)
	}
	before := mustTime(t, "2026-10-27T10:04:59Z")
	if inConfluenceWindow(before, &start, end) {
		t.Fatalf("page updated at %v belongs to the previous window", before)
	}
}
