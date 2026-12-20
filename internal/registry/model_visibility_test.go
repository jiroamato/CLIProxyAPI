package registry

import "testing"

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
}
