package registry

import "testing"

func TestModelFamilyAliasTargets(t *testing.T) {
	for _, tc := range []struct{ target, family string }{
		{"claude3-opus", "claude"},
		{"gemini4-neon", "gemini"},
		{"bedrock:anthropic.claude-sonnet-5", "claude"},
		{"geminix", ""},
		{"gemini4you", ""},
		{"opus-mt-en-de", ""},
		{"not-claude", ""},
	} {
		t.Run(tc.target, func(t *testing.T) {
			r := newTestModelRegistry()
			r.RegisterClient("a", "compat", []*ModelInfo{{ID: "assistant", AliasTargets: []string{tc.target}}})
			for _, client := range []string{"openai", "claude", "gemini"} {
				want := tc.family == "" || tc.family == client
				if listed := len(r.GetPublicModels(client)) == 1; listed != want {
					t.Errorf("%s listed alias = %v, want %v", client, listed, want)
				}
			}
			if allowed := r.CodexModelAllowed("assistant"); allowed != (tc.family == "") {
				t.Errorf("Codex allowed alias = %v, want %v", allowed, tc.family == "")
			}
		})
	}
}

func TestModelFamilyLiveAliases(t *testing.T) {
	r := newTestModelRegistry()
	check := func(visible bool) {
		t.Helper()
		models := r.GetPublicModels("openai")
		if (len(models) == 1) != visible || r.CodexModelAllowed("shared") != visible {
			t.Errorf("catalog %v, Codex allowed %v, want visible %v", models, r.CodexModelAllowed("shared"), visible)
		}
	}
	r.RegisterClient("a", "compat", []*ModelInfo{{ID: "shared", MetadataModelID: "gemini-4"}})
	r.RegisterClient("b", "compat", []*ModelInfo{{ID: "shared", MetadataModelID: "gpt-5"}})
	check(false)
	r.UnregisterClient("a")
	check(true)
	r.RegisterClient("c", "claude", []*ModelInfo{{ID: "shared", SourceModelID: "claude-opus-5-5"}})
	check(false)
	r.UnregisterClient("c")
	check(true)
	r.RegisterClient("d", "compat", []*ModelInfo{{ID: "Shared", MetadataModelID: "gemini-4"}})
	check(false)
	if r.CodexModelAllowed("SHARED(high)") {
		t.Error("a second credential matches the base alias regardless of case")
	}
	r.UnregisterClient("d")
	check(true)
}

func TestModelFamilySuffixRoutes(t *testing.T) {
	r := newTestModelRegistry()
	r.RegisterClient("a", "first", []*ModelInfo{
		{ID: "assistant", MetadataModelID: "claude-opus-5-5"},
		{ID: "single", MetadataModelID: "gemini-4-neon"},
		{ID: "single(low)", MetadataModelID: "kimi-k2"},
	})
	r.RegisterClient("b", "second", []*ModelInfo{{ID: "assistant(low)", MetadataModelID: "kimi-k2"}})
	models := r.GetPublicModels("openai")
	if len(models) != 1 || models[0]["id"] != "single(low)" {
		t.Fatalf("unexpected suffix routes: %v", models)
	}
	if r.CodexModelAllowed("assistant(low)") || !r.CodexModelAllowed("single(low)") {
		t.Error("suffix routes disagree with Codex discovery")
	}
	r.RegisterClient("c", "third", []*ModelInfo{{ID: "zb(high)", MetadataModelID: "kimi-k2"}})
	r.RegisterClient("d", "fourth", []*ModelInfo{{ID: "Zb", MetadataModelID: "gemini-4-neon"}})
	if r.CodexModelAllowed("Zb(high)") || !r.CodexModelAllowed("zb(high)") {
		t.Error("a lowercase suffix match must preserve the requested base for other providers")
	}
}
