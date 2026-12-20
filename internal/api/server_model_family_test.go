package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/gorilla/websocket"
	claudemodels "github.com/router-for-me/CLIProxyAPI/v8/internal/client/claude/models"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/home"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestModelFamilyCatalogs(t *testing.T) {
	for _, source := range []string{"local", "home"} {
		t.Run(source, func(t *testing.T) {
			server := newTestServer(t)
			if source == "home" {
				previous := home.Current()
				client, _, _ := newReadyHomeCatalogClient(t, `{"claude":[
					{"id":"claude-sonnet-5"},{"id":"team/Gemini-4"},{"id":"plain-alias","name":"models/opus-5"},
					{"id":"us.anthropic.claude-sonnet-4-v1:0"},{"id":"opus-mt-en-de"},{"id":"team/not-claude"},{"id":"geminix"}]}`)
				home.SetCurrent(client)
				t.Cleanup(func() { home.SetCurrent(previous) })
				server.cfg.Home.Enabled = true
			} else {
				reg := registry.GetGlobalRegistry()
				reg.RegisterClient(t.Name(), "claude", []*registry.ModelInfo{
					{ID: "claude-sonnet-5"}, {ID: "team/Gemini-4"}, {ID: "plain-alias", SourceModelID: "opus-5"},
					{ID: "us.anthropic.claude-sonnet-4-v1:0"}, {ID: "opus-mt-en-de"}, {ID: "team/not-claude"}, {ID: "geminix"},
				})
				t.Cleanup(func() { reg.UnregisterClient(t.Name()) })
			}
			get := func(path, ua string, status int) ojson.Result {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Header.Set("Authorization", "Bearer test-key")
				req.Header.Set("User-Agent", ua)
				rr := httptest.NewRecorder()
				server.engine.ServeHTTP(rr, req)
				if rr.Code != status {
					t.Errorf("%s %s: status %d, want %d", ua, path, rr.Code, status)
				}
				return ojson.Parse(rr.Body.String())
			}
			for _, tc := range []struct {
				path, ua, list, key string
				claude, gemini      bool
			}{
				{"/v1/models", "", "data", "id", false, false},
				{"/v1/models?client_version=cpa", "", "models", "slug", false, false},
				{"/v1/models", "grok-shell/0.2.119", "data", "id", false, false},
				{"/muse-code/models", "", "data", "id", false, false},
				{"/v1/models", "claude-cli/1", "data", "id", true, false},
				{"/v1beta/models", "", "models", "name", false, true},
			} {
				seen := map[string]bool{}
				for _, m := range get(tc.path, tc.ua, 200).Get(tc.list).Array() {
					id := m.Get(tc.key).String()
					if tc.claude {
						id = claudemodels.ResolveClaudeModelIDPrefix(id)
					}
					seen[strings.TrimPrefix(id, "models/")] = true
				}
				for id, want := range map[string]bool{
					"us.anthropic.claude-sonnet-4-v1:0": tc.claude,
					"opus-mt-en-de":                     true,
					"claude-sonnet-5":                   tc.claude,
					"team/Gemini-4":                     tc.gemini,
					"plain-alias":                       tc.claude,
					"team/not-claude":                   true,
					"geminix":                           true,
				} {
					if seen[id] != want {
						t.Errorf("%s %s: %q visibility = %v, want %v", tc.ua, tc.path, id, seen[id], want)
					}
				}
			}
			get("/v1/models/claude-sonnet-5", "", 404)
			get("/v1/models/team/Gemini-4?client_version=cpa", "", 404)
			get("/v1/models/claude-sonnet-5", "claude-cli/1", 200)
			get("/v1beta/models/claude-sonnet-5", "", 404)
			get("/v1beta/models/team/Gemini-4", "", 200)
		})
	}
}

type modelFamilyRefreshRouter func()

func (modelFamilyRefreshRouter) HasModelRouters() bool { return true }

func (r modelFamilyRefreshRouter) RouteModel(context.Context, pluginapi.ModelRouteRequest) (pluginapi.ModelRouteResponse, bool) {
	r()
	return pluginapi.ModelRouteResponse{}, false
}

func TestModelFamilyRequests(t *testing.T) {
	server := newTestServer(t)
	exec := &serverResponsesWebsocketCaptureExecutor{}
	server.handlers.AuthManager.RegisterExecutor(exec)
	entry := &auth.Auth{ID: t.Name(), Provider: "codex", Status: auth.StatusActive}
	if _, err := server.handlers.AuthManager.Register(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	reg := registry.GetGlobalRegistry()
	reg.RegisterClient(entry.ID, entry.Provider, []*registry.ModelInfo{
		{ID: "allowed"}, {ID: "claude-sonnet-5", Created: 100}, {ID: "gemini-4"},
		{ID: "other", MetadataModelID: "models/gemini-4"},
	})
	t.Cleanup(func() { reg.UnregisterClient(entry.ID) })
	post := func(path, model, ua string, stream bool, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(fmt.Sprintf(`{"model":%q,"input":[],"stream":%t}`, model, stream)))
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("User-Agent", ua)
		rr := httptest.NewRecorder()
		server.engine.ServeHTTP(rr, req)
		if rr.Code != want || (want == 400 && !strings.Contains(rr.Body.String(), "not available to Codex")) {
			t.Errorf("%s %s: status %d, want %d, body %s", path, model, rr.Code, want, rr.Body.String())
		}
	}
	for _, base := range []string{"/v1", "/backend-api/codex"} {
		post(base+"/responses", "claude-sonnet-5", "", true, 400)
		post(base+"/responses", "us.anthropic.claude-opus-5-v1:0", "", false, 400)
		post(base+"/responses", "mythos-5-2", "", false, 400)
		post(base+"/alpha/search", "sonnet-5", "", false, 400)
		post(base+"/responses", "team/models/GeMiNi-4(high)", "", false, 400)
		post(base+"/responses/compact", "haiku-5", "", false, 400)
		post(base+"/responses", "other(high)", "", false, 400)
		post(base+"/responses", "OTHER(high)", "", false, 400)
		post(base+"/responses/compact", "auto(high)", "", false, 400)
	}
	for _, ua := range []string{"codex-rs/0.150", "codex_app_server/0.150", "codex-app-server/0.150", "codex_vscode/0.153"} {
		post("/v1/chat/completions", "gemini-4", ua, true, 400)
	}
	post("/v1/completions", "fable-5", "codex_cli_rs", false, 400)
	const preferred = "temporary-default"
	defer reg.UnregisterClient(preferred)
	server.handlers.SetModelRouterHost(modelFamilyRefreshRouter(func() { reg.UnregisterClient(preferred) }))
	publishDefault := func() {
		t.Helper()
		reg.RegisterClient(preferred, "codex", []*registry.ModelInfo{{ID: preferred, Created: 200}})
		if got := server.handlers.ResolveRequestedModelName("auto"); got != preferred {
			t.Fatalf("initial auto selection = %s, want %s", got, preferred)
		}
	}
	for _, path := range []string{"/v1/responses", "/v1/responses/compact", "/v1/chat/completions"} {
		publishDefault()
		post(path, "auto", "codex_app_server/0.150", false, 400)
	}
	for _, path := range []string{"/v1/responses", "/v1/responses/compact", "/v1/chat/completions", "/v1/alpha/search"} {
		for _, body := range []string{`{"model":"gemini-4","model":"allowed","input":[]}`, `{"model":"allowed","model":"gemini-4","input":[]}`} {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer test-key")
			req.Header.Set("User-Agent", "codex_cli_rs")
			rr := httptest.NewRecorder()
			server.engine.ServeHTTP(rr, req)
			if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "duplicate model") {
				t.Errorf("%s accepted ambiguous model fields: %d %s", path, rr.Code, rr.Body.String())
			}
		}
	}
	if got := exec.calls.Load(); got != 0 {
		t.Fatalf("blocked requests reached executor %d times", got)
	}
	post("/v1/chat/completions", "gemini-4", "", true, 200)

	done := make(chan struct{})
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		server.engine.ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http")+"/backend-api/codex/responses", http.Header{"Authorization": {"Bearer test-key"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if errClose := conn.Close(); errClose != nil {
			t.Error(errClose)
		}
		<-done
	}()
	for _, model := range []string{"gemini-4", "allowed", "claude-sonnet-5", "OTHER", "auto"} {
		if model == "auto" {
			publishDefault()
		}
		if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"`+model+`","input":[]}`)); errWrite != nil {
			t.Fatal(errWrite)
		}
		_, msg, errRead := conn.ReadMessage()
		if errRead != nil {
			t.Fatalf("WebSocket response for %s: %v", model, errRead)
		}
		event := ojson.ParseBytes(msg)
		if model == "allowed" {
			if event.Get("type").String() != "response.completed" {
				t.Fatalf("expected completed: %s", msg)
			}
		} else if event.Get("type").String() != "error" || event.Get("status").Int() != 400 {
			t.Fatalf("expected bad request: %s", msg)
		}
	}
	if got := exec.calls.Load(); got != 2 {
		t.Fatalf("got %d executions, want generic chat and allowed WebSocket turn", got)
	}
}
